package memory

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"time"
	"unicode"

	"devplatform/internal/app/modelconfig"
)

// encodeFloat32s serializes a float32 vector to little-endian bytes for SQLite BLOB storage.
func encodeFloat32s(vec []float32) []byte {
	if len(vec) == 0 {
		return nil
	}
	buf := make([]byte, len(vec)*4)
	for i, v := range vec {
		binary.LittleEndian.PutUint32(buf[i*4:(i+1)*4], math.Float32bits(v))
	}
	return buf
}

// decodeFloat32s deserializes little-endian bytes back into a float32 slice.
func decodeFloat32s(raw []byte) []float32 {
	if len(raw) == 0 || len(raw)%4 != 0 {
		return nil
	}
	n := len(raw) / 4
	out := make([]float32, n)
	for i := 0; i < n; i++ {
		bits := binary.LittleEndian.Uint32(raw[i*4 : (i+1)*4])
		out[i] = math.Float32frombits(bits)
	}
	return out
}

// cosineSimilarity computes normalized cosine similarity mapped to [0, 1].
func cosineSimilarity(a, b []float32) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, normA, normB float64
	for i := range a {
		fa := float64(a[i])
		fb := float64(b[i])
		dot += fa * fb
		normA += fa * fa
		normB += fb * fb
	}
	if normA == 0 || normB == 0 {
		return 0
	}
	cos := dot / (math.Sqrt(normA) * math.Sqrt(normB))
	if cos < 0 {
		return 0
	}
	if cos > 1 {
		return 1
	}
	return cos
}

// tokenize splits mixed CJK and ASCII text into normalized lowercase search tokens.
// ASCII words are kept whole; CJK sequences emit unigrams and bigrams so substring
// matching works accurately without an external CJK segmenter.
func tokenize(text string) []string {
	text = strings.ToLower(strings.TrimSpace(text))
	if text == "" {
		return nil
	}
	seen := make(map[string]struct{})
	var tokens []string
	add := func(tok string) {
		if tok == "" {
			return
		}
		if _, ok := seen[tok]; ok {
			return
		}
		seen[tok] = struct{}{}
		tokens = append(tokens, tok)
	}

	var asciiBuf strings.Builder
	var cjkRun []rune
	flushASCII := func() {
		if asciiBuf.Len() > 0 {
			add(asciiBuf.String())
			asciiBuf.Reset()
		}
	}
	flushCJK := func() {
		if len(cjkRun) == 0 {
			return
		}
		for i, r := range cjkRun {
			add(string(r))
			if i+1 < len(cjkRun) {
				add(string(cjkRun[i : i+2]))
			}
		}
		cjkRun = cjkRun[:0]
	}

	for _, r := range text {
		switch {
		case unicode.Is(unicode.Han, r):
			flushASCII()
			cjkRun = append(cjkRun, r)
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-':
			flushCJK()
			asciiBuf.WriteRune(r)
		default:
			flushASCII()
			flushCJK()
		}
	}
	flushASCII()
	flushCJK()
	return tokens
}

// scoreText computes a weighted keyword match score in [0, 1] across title, tags, and content.
func scoreText(queryRaw string, queryTokens []string, title, tags, content string) float64 {
	if len(queryTokens) == 0 {
		return 0
	}
	titleLower := strings.ToLower(title)
	tagsLower := strings.ToLower(tags)
	contentLower := strings.ToLower(content)
	qLower := strings.ToLower(strings.TrimSpace(queryRaw))

	var score, maxScore float64
	for _, tok := range queryTokens {
		w := 1.0
		if len([]rune(tok)) > 1 {
			w = 1.5
		}
		maxScore += w * 2.0

		fieldScore := 0.0
		if strings.Contains(titleLower, tok) {
			fieldScore += 2.0
		} else if strings.Contains(tagsLower, tok) {
			fieldScore += 1.6
		} else if strings.Contains(contentLower, tok) {
			fieldScore += 1.1
		}
		score += w * fieldScore
	}
	if maxScore == 0 {
		return 0
	}
	norm := score / maxScore
	// Exact phrase bonus
	if qLower != "" && (strings.Contains(titleLower, qLower) || strings.Contains(contentLower, qLower)) {
		norm += 0.25
	}
	if norm > 1 {
		norm = 1
	}
	return norm
}

// boostScore computes a normalized [0, 1] signal combining importance (1..5) and recency.
func boostScore(importance int, lastUsedAt *time.Time, updatedAt, now time.Time) float64 {
	if importance < 1 {
		importance = 1
	}
	if importance > 5 {
		importance = 5
	}
	imp := float64(importance) / 5.0
	ref := updatedAt
	if lastUsedAt != nil && lastUsedAt.After(ref) {
		ref = *lastUsedAt
	}
	days := now.Sub(ref).Hours() / 24.0
	if days < 0 {
		days = 0
	}
	recency := math.Exp(-days / 45.0)
	return 0.65*imp + 0.35*recency
}

// callEmbeddingEndpoint invokes an OpenAI-compatible /embeddings endpoint.
func callEmbeddingEndpoint(ctx context.Context, client *http.Client, endpoint modelconfig.ResolvedEmbeddingModel, input string) ([]float32, error) {
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	base := strings.TrimRight(strings.TrimSpace(endpoint.BaseURL), "/")
	if base == "" {
		return nil, fmt.Errorf("memory: embedding base url is empty")
	}
	payload := map[string]any{
		"model": endpoint.ModelID,
		"input": input,
	}
	if endpoint.Dimensions > 0 {
		payload["dimensions"] = endpoint.Dimensions
	}
	rawBody, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/embeddings", bytes.NewReader(rawBody))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if strings.TrimSpace(endpoint.APIKey) != "" {
		req.Header.Set("Authorization", "Bearer "+endpoint.APIKey)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("memory: embedding upstream %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var parsed struct {
		Data []struct {
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("memory: parse embedding response: %w", err)
	}
	if len(parsed.Data) == 0 || len(parsed.Data[0].Embedding) == 0 {
		return nil, fmt.Errorf("memory: empty embedding vector returned")
	}
	return parsed.Data[0].Embedding, nil
}
