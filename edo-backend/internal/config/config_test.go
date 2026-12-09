package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestExpand(t *testing.T) {
	env := map[string]string{"SET": "from-env", "EMPTY": ""}
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	cases := map[string]string{
		"${SET:fallback}":     "from-env",
		"${MISSING:fallback}": "fallback",
		"${MISSING:}":         "",
		"${MISSING}":          "",
		"${EMPTY:fallback}":   "", // set but empty still wins
		"a ${SET} b":          "a from-env b",
		"${MISSING:http://x}": "http://x",
		"no placeholders":     "no placeholders",
	}
	for in, want := range cases {
		if got := Expand(in, lookup); got != want {
			t.Errorf("Expand(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLoadShippedConfigWithProfileOverlay(t *testing.T) {
	dir := t.TempDir()
	base, err := os.ReadFile(filepath.Join("..", "..", "configs", "application.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "application.yml"), base, 0o600); err != nil {
		t.Fatal(err)
	}
	overlay := "server:\n  port: 9999\nauth:\n  session:\n    ttl: 1h\n"
	if err := os.WriteFile(filepath.Join(dir, "application-Test.yml"), []byte(overlay), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DB_HOST", "db.example")

	cfg, err := Load(dir, "Test")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.Port != 9999 {
		t.Errorf("port = %d, want overlay value 9999", cfg.Server.Port)
	}
	if cfg.Auth.Session.TTL != time.Hour {
		t.Errorf("ttl = %v, want overlay value 1h", cfg.Auth.Session.TTL)
	}
	if cfg.Auth.Session.CookieName != "edo_session" {
		t.Errorf("cookie name = %q: overlay must not erase base values", cfg.Auth.Session.CookieName)
	}
	if cfg.Datasource.Host != "db.example" {
		t.Errorf("host = %q, want value from environment", cfg.Datasource.Host)
	}
	if !cfg.Auth.Session.Secure {
		t.Error("session cookie must be Secure by default")
	}
}

func TestMissingProfileFileIsNotAnError(t *testing.T) {
	if _, err := Load(filepath.Join("..", "..", "configs"), "NoSuchProfile"); err != nil {
		t.Fatal(err)
	}
}

// Production and Staging keep files in RustFS; the keys come from the environment
// through application.yml, which the profile's s3 block must not erase.
func TestShippedProfilesUseS3(t *testing.T) {
	t.Setenv("S3_ENDPOINT", "http://rustfs:9000")
	t.Setenv("S3_ACCESS_KEY", "edo-backend")
	t.Setenv("S3_SECRET_KEY", "secret")
	for profile, bucket := range map[string]string{"Production": "urbanlab-edo-files", "Staging": "escrow-files"} {
		cfg := &Config{}
		dir := filepath.Join("..", "..", "configs")
		if err := loadFile(filepath.Join(dir, "application.yml"), cfg); err != nil {
			t.Fatal(err)
		}
		if err := loadFile(filepath.Join(dir, "application-"+profile+".yml"), cfg); err != nil {
			t.Fatal(err)
		}
		s := cfg.Files.S3
		if cfg.Files.Storage != "s3" || s.Endpoint != "http://rustfs:9000" || s.Bucket != bucket ||
			s.Prefix != "edo" || !s.PathStyle || s.AccessKey != "edo-backend" || s.SecretKey != "secret" {
			t.Errorf("%s files = %+v", profile, cfg.Files)
		}
	}
}

// Staging reaches its RustFS with the defaults in application-Staging.yml, no variables needed.
func TestStagingS3Defaults(t *testing.T) {
	for _, k := range []string{"S3_ENDPOINT", "S3_REGION", "S3_BUCKET", "S3_ACCESS_KEY", "S3_SECRET_KEY", "FILES_STORAGE"} {
		if v, ok := os.LookupEnv(k); ok {
			t.Setenv(k, v)
			os.Unsetenv(k)
		}
	}
	cfg := &Config{}
	dir := filepath.Join("..", "..", "configs")
	for _, f := range []string{"application.yml", "application-Staging.yml"} {
		if err := loadFile(filepath.Join(dir, f), cfg); err != nil {
			t.Fatal(err)
		}
	}
	s := cfg.Files.S3
	if cfg.Files.Storage != "s3" || s.Endpoint != "http://172.24.60.83:9000" || s.Region != "us-east-1" ||
		s.Bucket != "escrow-files" || s.Prefix != "edo" || s.AccessKey == "" || s.SecretKey == "" || !s.PathStyle {
		t.Errorf("staging files: storage %q endpoint %q region %q bucket %q key set %v", cfg.Files.Storage, s.Endpoint, s.Region, s.Bucket, s.AccessKey != "" && s.SecretKey != "")
	}
}
