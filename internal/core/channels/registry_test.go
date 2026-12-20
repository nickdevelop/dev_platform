package channels

import (
	"context"
	"errors"
	"testing"
)

type stubAdapter struct {
	desc ChannelDescriptor
}

func (s *stubAdapter) Descriptor() ChannelDescriptor { return s.desc }
func (s *stubAdapter) StartLogin(context.Context) (*LoginSession, error) {
	return nil, nil
}
func (s *stubAdapter) Listen(context.Context, Credentials, string, ListenCallbacks) error {
	return nil
}
func (s *stubAdapter) SendMessage(context.Context, Credentials, OutboundMessage, int) error {
	return nil
}
func (s *stubAdapter) SendTyping(context.Context, Credentials, string, bool) error {
	return nil
}

func TestRegistryRegisterGetAndDescriptors(t *testing.T) {
	reg := NewRegistry()

	if err := reg.Register(nil); err == nil {
		t.Fatal("expected error registering nil adapter")
	}
	if err := reg.Register(&stubAdapter{desc: ChannelDescriptor{Label: "missing-type"}}); err == nil {
		t.Fatal("expected error registering adapter without type")
	}

	aB := &stubAdapter{desc: ChannelDescriptor{Type: "wecom", Label: "WeCom"}}
	aA := &stubAdapter{desc: ChannelDescriptor{Type: "feishu", Label: "Feishu"}}
	if err := reg.Register(aB); err != nil {
		t.Fatalf("Register wecom: %v", err)
	}
	if err := reg.Register(aA); err != nil {
		t.Fatalf("Register feishu: %v", err)
	}
	if err := reg.Register(aA); err == nil {
		t.Fatal("expected error registering duplicate adapter type")
	}

	got, err := reg.Get("feishu")
	if err != nil || got != aA {
		t.Fatalf("Get(feishu) = (%v, %v), want (%v, nil)", got, err, aA)
	}
	if _, err := reg.Get("unknown"); !errors.Is(err, ErrUnknownChannel) {
		t.Fatalf("Get(unknown) err = %v, want ErrUnknownChannel", err)
	}

	descs := reg.Descriptors()
	if len(descs) != 2 || descs[0].Type != "feishu" || descs[1].Type != "wecom" {
		t.Fatalf("Descriptors() = %+v, want sorted [feishu, wecom]", descs)
	}
}
