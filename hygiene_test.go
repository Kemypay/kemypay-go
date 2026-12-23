package kemypay

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Words that must never appear in a published file of this repository, given by the first 16 hex characters of the
// SHA-256 of the lowercase word (so this file does not spell them).
var forbiddenFingerprints = map[string]bool{
	"7f9f0fee24a32d38": true,
	"32c002a10b29b0e3": true,
	"e0cdb825437213f3": true,
	"6fc5dc837b912078": true,
	"697e7458abc07661": true,
	"e112c4b7454aa135": true,
	"95a5bde3268419e6": true,
	"cb4043b2b7f31179": true,
	"7584adda721543c1": true,
	"3f5053b3ae70794b": true,
	"6f0831d7a692ac8d": true,
	"ec27fc4a6f37992f": true,
	"fb667a38e1128727": true,
	"795e3469e8c7cb05": true,
	"b74cc9496eed9308": true,
}

// Lengths of the forbidden words, to slide a window of each length over every file.
var forbiddenLengths = []int{5, 6, 7, 8, 9, 10}

var emailPattern = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)

// Files that are never published (see .gitattributes and .git/info/exclude).
func skipped(path string, d fs.DirEntry) bool {
	name := d.Name()
	if d.IsDir() {
		return name == ".git" || name == "node_modules"
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".ico":
		return true
	}
	return name == "OPEN_QUESTIONS.md" || name == ".env" || name == ".DS_Store"
}

func TestPublishedFilesStayClean(t *testing.T) {
	checked := 0
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if skipped(path, d) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		checked++
		text := strings.ToLower(string(raw))
		for _, n := range forbiddenLengths {
			for i := 0; i+n <= len(text); i++ {
				sum := sha256.Sum256([]byte(text[i : i+n]))
				if forbiddenFingerprints[hex.EncodeToString(sum[:])[:16]] {
					t.Errorf("%s: a forbidden word (provider, internal name or region wording) at byte %d", path, i)
				}
			}
		}
		for _, email := range emailPattern.FindAllString(string(raw), -1) {
			lower := strings.ToLower(email)
			if lower != "hi@kemypay.com" && !strings.HasSuffix(lower, ".example") {
				t.Errorf("%s: email %q (only hi@kemypay.com may appear)", path, email)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked < 10 {
		t.Fatalf("only %d files checked: the walk is broken", checked)
	}
}

// Fake keys must not look like real keys of another payment platform (secret scanners block them).
func TestFakeKeysLookFake(t *testing.T) {
	realLooking := regexp.MustCompile(`(?:sk|pk|rk)_(?:test|live)_[0-9]{2}[A-Za-z0-9]{10,}`)
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || skipped(path, d) {
			if d != nil && d.IsDir() && err == nil {
				return filepath.SkipDir
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if m := realLooking.FindString(string(raw)); m != "" {
			t.Errorf("%s: %q looks like a real key: use sk_test_fake_…", path, m)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
