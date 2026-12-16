package crypt

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
)

func TestSealOpen(t *testing.T) {
	v := NewTestVault()
	s := v.Seal(TaskText, "Toshkent shahar shartnomasi")
	if !IsSealed(s) || strings.Contains(s, "Toshkent") || !strings.HasPrefix(s, "enc:v2:1:") {
		t.Fatalf("sealed: %q", s)
	}
	if s == v.Seal(TaskText, "Toshkent shahar shartnomasi") {
		t.Fatal("two seals of the same text are equal: the nonce is not random")
	}
	got, err := v.Open(TaskText, s)
	if err != nil || got != "Toshkent shahar shartnomasi" {
		t.Fatalf("open: %q %v", got, err)
	}
	// Another column, another key, a changed byte, a plain value: all refused.
	if _, err := v.Open(EntryText, s); !errors.Is(err, ErrInvalid) {
		t.Fatalf("opened for another column: %v", err)
	}
	if _, err := NewTestVault().Open(TaskText, s); !errors.Is(err, ErrInvalid) {
		t.Fatalf("opened with another vault: %v", err)
	}
	raw := []byte(s)
	raw[len(raw)-3] ^= 1
	if _, err := v.Open(TaskText, string(raw)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("opened a changed value: %v", err)
	}
	if _, err := v.Open(TaskText, "plain text"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("opened a plain value: %v", err)
	}
	// Empty stays empty.
	if v.Seal(TaskText, "") != "" || v.SealPtr(TaskText, nil) != nil || v.SealPtr(TaskText, new(string)) != nil {
		t.Fatal("empty was sealed")
	}
	if got, err := v.Open(TaskText, ""); got != "" || err != nil {
		t.Fatalf("open empty: %q %v", got, err)
	}
}

func TestRotationReadsOldKeys(t *testing.T) {
	k1, k2, idx := randomBytes(32), randomBytes(32), randomBytes(32)
	old, _ := newVault(1, map[int64][]byte{1: k1}, idx)
	s := old.Seal(TaskText, "eski")
	rotated, err := newVault(2, map[int64][]byte{1: k1, 2: k2}, idx)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := rotated.Open(TaskText, s); err != nil || got != "eski" {
		t.Fatalf("old value after rotation: %q %v", got, err)
	}
	if n := rotated.Seal(TaskText, "yangi"); !strings.HasPrefix(n, "enc:v2:2:") {
		t.Fatalf("new value not under the new key: %q", n)
	}
}

func TestFields(t *testing.T) {
	v := NewTestVault()
	m := map[string]any{"text": "maxfiy", "custom": map[string]any{"region": "toshkent"}, "dueDate": "2026-12-31", "basisDocNo": nil}
	v.SealFields(HistoryValue, m, "text", "custom", "basisDocNo")
	if !IsSealed(m["text"].(string)) || !IsSealed(m["custom"].(string)) || m["dueDate"] != "2026-12-31" || m["basisDocNo"] != nil {
		t.Fatalf("sealed fields: %v", m)
	}
	raw, _ := json.Marshal(m)
	if bytes.Contains(raw, []byte("maxfiy")) || bytes.Contains(raw, []byte("toshkent")) {
		t.Fatalf("content readable: %s", raw)
	}
	opened, err := v.OpenFields(HistoryValue, raw)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(opened, []byte(`"text":"maxfiy"`)) || !bytes.Contains(opened, []byte(`"custom":{"region":"toshkent"}`)) {
		t.Fatalf("opened: %s", opened)
	}
	for _, x := range []string{`"RELEASED"`, `null`, `[1,2]`, ``} {
		if got, err := v.OpenFields(HistoryValue, []byte(x)); err != nil || string(got) != x {
			t.Fatalf("non-object %q came back as %q, %v", x, got, err)
		}
	}
}

func TestWords(t *testing.T) {
	v := NewTestVault()
	idx := v.Words("Toshkent shahridagi bino shartnomasi [[img:12]] №45-B", "TK-17/2026")
	has := func(q string) bool {
		toks := v.Query(q)
		if len(toks) == 0 {
			return false
		}
		for _, tok := range toks {
			if !slices.Contains(idx, tok) {
				return false
			}
		}
		return true
	}
	for _, q := range []string{"shartnoma", "shartn", "SHART", "Toshkent shahr", "toshkent", "bino", "45", "tk 17", "2026",
		"ТОШКЕНТ", "Шартнома", "шаҳр"} {
		if !has(q) {
			t.Errorf("%q does not find the text", q)
		}
	}
	// Not the middle of a word, not the image marker, not a longer word.
	for _, q := range []string{"artnom", "img", "12", "shahar", "xyz"} {
		if has(q) {
			t.Errorf("%q finds the text", q)
		}
	}
	// Apostrophes in all their spellings, and Cyrillic, give the same tokens.
	a := v.Words("oʻzbekiston maʼlumot")
	for _, q := range []string{"o'zbekiston", "o‘zbek", "o`zbekiston", "ўзбекистон", "маълумот", "ma'lumot"} {
		for _, tok := range v.Query(q) {
			if !slices.Contains(a, tok) {
				t.Errorf("%q does not find «oʻzbekiston maʼlumot»", q)
			}
		}
	}
	// Word-initial е is ye.
	if !slices.Contains(v.Words("yer maydoni"), v.Query("ер")[0]) {
		t.Error("ер does not find yer")
	}
	if len(v.Query(" ,.- ")) != 0 {
		t.Error("punctuation gives tokens")
	}
	// Another installation's key gives other tokens.
	if slices.Equal(v.Query("shartnoma"), NewTestVault().Query("shartnoma")) {
		t.Error("tokens do not depend on the key")
	}
}

func TestFileStream(t *testing.T) {
	v := NewTestVault()
	for _, size := range []int{0, 1, chunkSize - 1, chunkSize, chunkSize + 1, 3*chunkSize + 17} {
		plain := make([]byte, size)
		rand.Read(plain)
		k, sealed := v.NewFileKey()
		var enc bytes.Buffer
		if err := Encrypt(&enc, bytes.NewReader(plain), k); err != nil {
			t.Fatal(err)
		}
		if int64(enc.Len()) != EncryptedSize(int64(size)) {
			t.Fatalf("size %d: stored %d, EncryptedSize %d", size, enc.Len(), EncryptedSize(int64(size)))
		}
		k2, err := v.OpenFileKey(sealed)
		if err != nil {
			t.Fatal(err)
		}
		r, err := Decrypt(bytes.NewReader(enc.Bytes()), k2)
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(r)
		if err != nil || !bytes.Equal(got, plain) {
			t.Fatalf("size %d: round trip failed: %v", size, err)
		}
		if size < chunkSize+1 {
			continue
		}
		stored := enc.Bytes()
		// cut off the last chunk
		if _, err := readAll(stored[:headerSize+chunkSize+tagOverhead], k); !errors.Is(err, ErrFileInvalid) {
			t.Fatalf("cut file read: %v", err)
		}
		// a changed byte
		changed := bytes.Clone(stored)
		changed[headerSize+10] ^= 1
		if _, err := readAll(changed, k); !errors.Is(err, ErrFileInvalid) {
			t.Fatalf("changed file read: %v", err)
		}
		// two chunks swapped
		if size >= 3*chunkSize {
			c := chunkSize + tagOverhead
			swapped := bytes.Clone(stored)
			copy(swapped[headerSize:], stored[headerSize+c:headerSize+2*c])
			copy(swapped[headerSize+c:], stored[headerSize:headerSize+c])
			if _, err := readAll(swapped, k); !errors.Is(err, ErrFileInvalid) {
				t.Fatalf("reordered file read: %v", err)
			}
		}
		// another file's key
		other, _ := v.NewFileKey()
		if _, err := readAll(stored, other); !errors.Is(err, ErrFileInvalid) {
			t.Fatalf("read with another key: %v", err)
		}
	}
}

func readAll(b []byte, k FileKey) ([]byte, error) {
	r, err := Decrypt(bytes.NewReader(b), k)
	if err != nil {
		return nil, err
	}
	return io.ReadAll(r)
}

func TestParseMasterKey(t *testing.T) {
	k := randomBytes(32)
	for _, s := range []string{base64.StdEncoding.EncodeToString(k), base64.RawURLEncoding.EncodeToString(k), hex.EncodeToString(k),
		" " + base64.StdEncoding.EncodeToString(k) + "\n"} {
		got, err := ParseMasterKey(s)
		if err != nil || !bytes.Equal(got, k) {
			t.Fatalf("%q: %v", s, err)
		}
	}
	if _, err := ParseMasterKey(""); !errors.Is(err, ErrNoMasterKey) {
		t.Fatalf("empty: %v", err)
	}
	for _, s := range []string{"short", base64.StdEncoding.EncodeToString(randomBytes(16))} {
		if _, err := ParseMasterKey(s); err == nil {
			t.Fatalf("%q accepted", s)
		}
	}
}

func TestValueTokens(t *testing.T) {
	v := NewTestVault()
	if v.Value("region", "toshkent") == v.Value("priority", "toshkent") || v.Value("a", "bc") == v.Value("ab", "c") {
		t.Fatal("value tokens collide across fields")
	}
	if v.Value("region", "toshkent") != v.Value("region", "toshkent") {
		t.Fatal("value token is not stable")
	}
}
