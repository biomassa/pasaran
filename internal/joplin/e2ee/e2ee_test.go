package e2ee

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The fixtures in ../testdata/target were written by the official Joplin CLI
// (3.7) with E2EE enabled and the master password "test123".
const fixturePassword = "test123"

func loadFixtureKeys(t *testing.T) *Keys {
	t.Helper()
	raw, err := os.ReadFile("../testdata/target/info.json")
	if err != nil {
		t.Fatal(err)
	}
	var info struct {
		ActiveMasterKeyID struct {
			Value string `json:"value"`
		} `json:"activeMasterKeyId"`
		MasterKeys []MasterKey `json:"masterKeys"`
	}
	if err := json.Unmarshal(raw, &info); err != nil {
		t.Fatal(err)
	}
	keys := NewKeys()
	for _, mk := range info.MasterKeys {
		plain, err := DecryptMasterKey(mk.EncryptionMethod, mk.Content, fixturePassword)
		if err != nil {
			t.Fatalf("decrypt master key %s: %v", mk.ID, err)
		}
		if len(plain) != 512 {
			t.Fatalf("master key plaintext length %d, want 512", len(plain))
		}
		keys.Add(mk.ID, plain)
	}
	keys.ActiveID = info.ActiveMasterKeyID.Value
	return keys
}

func TestWrongPasswordFails(t *testing.T) {
	raw, _ := os.ReadFile("../testdata/target/info.json")
	var info struct{ MasterKeys []MasterKey }
	json.Unmarshal(raw, &info)
	if _, err := DecryptMasterKey(info.MasterKeys[0].EncryptionMethod, info.MasterKeys[0].Content, "wrong"); err == nil {
		t.Fatal("expected an error for a wrong password")
	}
}

func cipherText(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.SplitSeq(string(raw), "\n") {
		if v, ok := strings.CutPrefix(line, "encryption_cipher_text: "); ok {
			return v
		}
	}
	t.Fatalf("%s has no cipher text", path)
	return ""
}

func TestDecryptJoplinItems(t *testing.T) {
	keys := loadFixtureKeys(t)
	files, _ := filepath.Glob("../testdata/target/*.md")
	if len(files) == 0 {
		t.Fatal("no fixtures")
	}
	found := false
	for _, f := range files {
		plain, err := keys.DecryptString(cipherText(t, f))
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		id := strings.TrimSuffix(filepath.Base(f), ".md")
		if !strings.Contains(plain, "id: "+id) {
			t.Errorf("%s: plaintext does not contain its id:\n%s", f, plain)
		}
		if strings.Contains(plain, "Ünïcödé 🎉 emoji") {
			found = true
		}
	}
	if !found {
		t.Error("no fixture contained the unicode test body")
	}
}

func TestDecryptJoplinResourceBlob(t *testing.T) {
	keys := loadFixtureKeys(t)
	want, err := os.ReadFile("../testdata/pic.png")
	if err != nil {
		t.Fatal(err)
	}
	blobs, _ := filepath.Glob("../testdata/target/.resource/*")
	matched := false
	for _, b := range blobs {
		raw, err := os.ReadFile(b)
		if err != nil {
			t.Fatal(err)
		}
		got, err := keys.DecryptBytes(string(raw))
		if err != nil {
			t.Fatalf("%s: %v", b, err)
		}
		if bytes.Equal(got, want) {
			matched = true
		}
	}
	if !matched {
		t.Error("no resource blob decrypted to pic.png")
	}
}

func TestStringRoundTrip(t *testing.T) {
	keys := loadFixtureKeys(t)
	// Longer than one chunk, with a surrogate pair across the chunk border.
	s := strings.Repeat("a", stringV1ChunkSize-1) + "🎉" + strings.Repeat("ü\n", 70000)
	enc, err := keys.EncryptString(s)
	if err != nil {
		t.Fatal(err)
	}
	h, _, err := DecodeHeader(enc)
	if err != nil || h.Method != StringV1 || h.MasterKeyID != keys.ActiveID {
		t.Fatalf("header %+v, %v", h, err)
	}
	got, err := keys.DecryptString(enc)
	if err != nil {
		t.Fatal(err)
	}
	if got != s {
		t.Fatal("round trip changed the string")
	}
}

func TestBytesRoundTrip(t *testing.T) {
	keys := loadFixtureKeys(t)
	data := bytes.Repeat([]byte{0, 1, 2, 255}, 100000)
	enc, err := keys.EncryptBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	got, err := keys.DecryptBytes(enc)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, data) {
		t.Fatal("round trip changed the data")
	}
}

func TestNewMasterKey(t *testing.T) {
	plain, content, err := NewMasterKeyContent("pw")
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecryptMasterKey(KeyV1, content, "pw")
	if err != nil || got != plain {
		t.Fatalf("got %q, %v", got, err)
	}
}
