package tools

import (
	"fmt"
	"strings"
)

// applyEditMatch locates oldStr in content using progressive matching:
// 1. Exact match.
// 2. Line-ending normalized (LF/CRLF) match.
// 3. Pi-style lightweight fuzzy match (trailing whitespace per line, smart quotes,
//    Unicode dashes, special spaces), allowed ONLY when replaceAll is false and
//    the normalized needle matches uniquely (exactly 1 occurrence).
//
// Line endings of the original file are preserved in the replaced output.
func applyEditMatch(content, oldStr, newStr string, replaceAll bool, displayPath string) (string, int, error) {
	// 1. Exact match
	if count := strings.Count(content, oldStr); count > 0 {
		if count > 1 && !replaceAll {
			return "", 0, fmt.Errorf("edit_file failed: old_string matches %d occurrences in %s. Please provide more surrounding context to uniquely identify the location, or set replace_all: true", count, displayPath)
		}
		if replaceAll {
			return strings.ReplaceAll(content, oldStr, newStr), count, nil
		}
		return strings.Replace(content, oldStr, newStr, 1), 1, nil
	}

	// 2. CRLF <-> LF line ending normalization
	usesCRLF := strings.Contains(content, "\r\n")
	normContent := normalizeLF(content)
	normOld := normalizeLF(oldStr)
	normNew := normalizeLF(newStr)

	if count := strings.Count(normContent, normOld); count > 0 {
		if count > 1 && !replaceAll {
			return "", 0, fmt.Errorf("edit_file failed: old_string matches %d occurrences in %s. Please provide more surrounding context to uniquely identify the location, or set replace_all: true", count, displayPath)
		}
		var updatedNorm string
		var replaced int
		if replaceAll {
			updatedNorm = strings.ReplaceAll(normContent, normOld, normNew)
			replaced = count
		} else {
			updatedNorm = strings.Replace(normContent, normOld, normNew, 1)
			replaced = 1
		}
		return restoreLineEndings(updatedNorm, usesCRLF), replaced, nil
	}

	// 3. Lightweight fuzzy match (line-based, unique match only)
	if !replaceAll {
		if updated, ok, multiErr := tryFuzzyUniqueLineMatch(normContent, normOld, normNew); multiErr != nil {
			return "", 0, multiErr
		} else if ok {
			return restoreLineEndings(updated, usesCRLF), 1, nil
		}
	}

	return "", 0, fmt.Errorf("edit_file failed: old_string not found in %s. Please verify the exact text including whitespace and line breaks", displayPath)
}

func normalizeLF(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

func restoreLineEndings(lfContent string, usesCRLF bool) string {
	if !usesCRLF {
		return lfContent
	}
	return strings.ReplaceAll(lfContent, "\n", "\r\n")
}

// normalizeLineForFuzzy strips trailing whitespace and normalizes typographic
// quotes, dashes, and non-breaking/ideographic spaces to ASCII equivalents.
func normalizeLineForFuzzy(line string) string {
	line = strings.TrimRight(line, " \t")
	var sb strings.Builder
	sb.Grow(len(line))
	for _, r := range line {
		switch r {
		case '\u2018', '\u2019', '\u201A', '\u201B':
			sb.WriteByte('\'')
		case '\u201C', '\u201D', '\u201E', '\u201F':
			sb.WriteByte('"')
		case '\u2010', '\u2011', '\u2012', '\u2013', '\u2014', '\u2015', '\u2212':
			sb.WriteByte('-')
		case '\u00A0', '\u2002', '\u2003', '\u2004', '\u2005', '\u2006',
			'\u2007', '\u2008', '\u2009', '\u200A', '\u202F', '\u205F', '\u3000':
			sb.WriteByte(' ')
		default:
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

func tryFuzzyUniqueLineMatch(normContent, normOld, normNew string) (string, bool, error) {
	oldLines := strings.Split(normOld, "\n")
	contentLines := strings.Split(normContent, "\n")
	if len(oldLines) == 0 || len(oldLines) > len(contentLines) {
		return "", false, nil
	}

	fuzzyOld := make([]string, len(oldLines))
	for i, l := range oldLines {
		fuzzyOld[i] = normalizeLineForFuzzy(l)
	}

	fuzzyContent := make([]string, len(contentLines))
	for i, l := range contentLines {
		fuzzyContent[i] = normalizeLineForFuzzy(l)
	}

	matchStart := -1
	matchCount := 0
	n := len(fuzzyOld)

	for i := 0; i <= len(fuzzyContent)-n; i++ {
		matched := true
		for j := 0; j < n; j++ {
			if fuzzyContent[i+j] != fuzzyOld[j] {
				matched = false
				break
			}
		}
		if matched {
			matchStart = i
			matchCount++
			if matchCount > 1 {
				return "", false, fmt.Errorf("edit_file failed: fuzzy match found multiple occurrences. Please provide more surrounding context")
			}
		}
	}

	if matchCount != 1 {
		return "", false, nil
	}

	newLines := strings.Split(normNew, "\n")
	resultLines := make([]string, 0, len(contentLines)-n+len(newLines))
	resultLines = append(resultLines, contentLines[:matchStart]...)
	resultLines = append(resultLines, newLines...)
	resultLines = append(resultLines, contentLines[matchStart+n:]...)
	return strings.Join(resultLines, "\n"), true, nil
}
