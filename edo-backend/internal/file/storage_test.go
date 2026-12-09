package file

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"edo-backend/internal/config"
)

// The S3 storage checks the bucket and the key before the server starts (RustFS, MinIO, ...).
func TestS3StorageChecksBucketAtStart(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=edo-backend/"):
			w.WriteHeader(403)
			io.WriteString(w, `<Error><Code>InvalidAccessKeyId</Code><Message>no such key</Message></Error>`)
		case r.Method == "GET" && strings.TrimSuffix(r.URL.Path, "/") == "/urbanlab-edo-files" && r.URL.Query().Get("list-type") == "2":
			io.WriteString(w, `<ListBucketResult><Name>urbanlab-edo-files</Name><KeyCount>0</KeyCount><IsTruncated>false</IsTruncated></ListBucketResult>`)
		default:
			w.WriteHeader(404)
			io.WriteString(w, `<Error><Code>NoSuchBucket</Code><Message>no such bucket</Message></Error>`)
		}
	}))
	t.Cleanup(srv.Close)
	ok := config.S3{Endpoint: srv.URL, Bucket: "urbanlab-edo-files", AccessKey: "edo-backend", SecretKey: "s", PathStyle: true}
	if _, err := NewStorage(context.Background(), config.Files{Storage: "s3", S3: ok}); err != nil {
		t.Fatalf("good settings: %v", err)
	}
	bad := map[string]func(*config.S3){
		"missing bucket": func(c *config.S3) { c.Bucket = "other" },
		"wrong key":      func(c *config.S3) { c.AccessKey = "root" },
		"no key":         func(c *config.S3) { c.AccessKey, c.SecretKey = "", "" },
		"no bucket":      func(c *config.S3) { c.Bucket = "" },
	}
	hints := map[string]string{"missing bucket": "does not exist", "wrong key": "no user with this access key"}
	for name, change := range bad {
		c := ok
		change(&c)
		_, err := NewStorage(context.Background(), config.Files{Storage: "s3", S3: c})
		if err == nil {
			t.Errorf("%s: the storage started", name)
		} else if h := hints[name]; h != "" && !strings.Contains(err.Error(), h) {
			t.Errorf("%s: error does not say why: %v", name, err)
		}
	}
}
