package secret

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"testing"
)

func newKey() string {
	k := make([]byte, 32)
	rand.Read(k)
	return base64.StdEncoding.EncodeToString(k)
}

func TestRoundTrip(t *testing.T) {
	box, err := New(newKey())
	if err != nil {
		t.Fatal(err)
	}
	a, _ := box.Seal("client-secret")
	b, _ := box.Seal("client-secret")
	if a == b {
		t.Error("sealing the same value twice gave the same output: nonce is not random")
	}
	if !IsSealed(a) || IsSealed("client-secret") {
		t.Error("IsSealed is wrong")
	}
	if got, err := box.Open(a); err != nil || got != "client-secret" {
		t.Errorf("Open = %q, %v", got, err)
	}
}

func TestTamperedOrForeignValueIsRejected(t *testing.T) {
	box, _ := New(newKey())
	other, _ := New(newKey())
	sealed, _ := box.Seal("value")

	tampered := sealed[:len(sealed)-2] + "AA"
	for name, v := range map[string]string{"tampered": tampered, "plain": "value", "empty": "", "short": prefix + "AA"} {
		if _, err := box.Open(v); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
	if _, err := other.Open(sealed); !errors.Is(err, ErrInvalid) {
		t.Errorf("another key opened the value: %v", err)
	}
}

func TestNoKey(t *testing.T) {
	box, err := New("")
	if err != nil || box != nil {
		t.Fatalf("empty key: box=%v err=%v", box, err)
	}
	if _, err := box.Seal("x"); !errors.Is(err, ErrNoKey) {
		t.Errorf("Seal without key: %v", err)
	}
	if _, err := box.Open("x"); !errors.Is(err, ErrNoKey) {
		t.Errorf("Open without key: %v", err)
	}
}

func TestBadKey(t *testing.T) {
	for _, k := range []string{"not base64 !!", base64.StdEncoding.EncodeToString([]byte("too short"))} {
		if _, err := New(k); err == nil {
			t.Errorf("key %q accepted", k)
		}
	}
}
