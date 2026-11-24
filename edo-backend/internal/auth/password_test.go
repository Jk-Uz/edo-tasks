package auth

import (
	"strings"
	"testing"
)

func TestPasswordRoundTrip(t *testing.T) {
	hash, err := HashPassword("to'g'ri parol")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(hash, "$argon2id$v=19$") {
		t.Fatalf("unexpected format: %s", hash)
	}
	if ok, err := VerifyPassword("to'g'ri parol", hash); err != nil || !ok {
		t.Errorf("correct password rejected: ok=%v err=%v", ok, err)
	}
	if ok, err := VerifyPassword("noto'g'ri", hash); err != nil || ok {
		t.Errorf("wrong password accepted: ok=%v err=%v", ok, err)
	}
}

func TestHashesDiffer(t *testing.T) {
	a, _ := HashPassword("same")
	b, _ := HashPassword("same")
	if a == b {
		t.Error("two hashes of one password are equal: salt is not random")
	}
}

func TestMalformedHashIsAnError(t *testing.T) {
	for _, h := range []string{
		"",
		"plain",
		"$bcrypt$x$y$z$w",
		"$argon2id$v=19$m=0,t=2,p=2$c2FsdA$aGFzaA",        // zero memory
		"$argon2id$v=19$m=99999999,t=2,p=2$c2FsdA$aGFzaA", // absurd memory
		"$argon2id$v=19$m=65536,t=2,p=2$!!!$aGFzaA",       // bad salt
	} {
		if ok, err := VerifyPassword("x", h); err == nil || ok {
			t.Errorf("hash %q: ok=%v err=%v, want an error", h, ok, err)
		}
	}
}
