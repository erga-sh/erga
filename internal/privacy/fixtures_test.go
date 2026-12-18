package privacy

import (
	"bytes"
	"strings"
	"testing"
)

// Synthetic fixtures only. Token-shaped values are assembled from a rule
// prefix and a generated body, so the repository holds no complete
// token-shaped string (spec/REDACTION.md, test fixtures).

const (
	upperDigits = "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	alnum       = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
)

// body returns n deterministic, varied characters from alphabet.
func body(n int, alphabet string) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = alphabet[(i*7+i/len(alphabet))%len(alphabet)]
	}
	return string(b)
}

func awsKey() string      { return "AK" + "IA" + body(16, upperDigits) }
func googleKey() string   { return "AI" + "za" + body(35, alnum+"_-") }
func githubToken() string { return "gh" + "p_" + body(36, alnum) }
func gitlabToken() string { return "gl" + "pat-" + body(20, alnum) }
func bearerValue() string { return body(24, alnum+"._~+/") }
func password() string    { return "Zq8" + body(13, alnum+"#$") }

func keyBlock(kind, material string) string {
	return "-----BEGIN " + kind + "-----\n" + material + "\n-----END " + kind + "-----"
}

func keyMaterial() string { return body(64, alnum+"+/") }

// secrets lists every fixture value whose full text must never leave the
// engine, together with the prefix that may (the rule's fixed prefix).
func secrets() map[string]string {
	return map[string]string{
		awsKey():      "AKIA",
		googleKey():   "AIza",
		githubToken(): "ghp_",
		gitlabToken(): "glpat-",
		bearerValue(): "",
		password():    "",
		keyMaterial(): "",
	}
}

// assertNoLeak fails if out contains any fixture secret or a part of one
// longer than its fixed prefix.
func assertNoLeak(t *testing.T, what string, out []byte) {
	t.Helper()
	for secret, prefix := range secrets() {
		rest := strings.TrimPrefix(secret, prefix)
		// Any 8-byte window of the secret beyond the prefix is a leak.
		for i := 0; i+8 <= len(rest); i++ {
			if bytes.Contains(out, []byte(rest[i:i+8])) {
				t.Fatalf("%s contains part of a fixture secret", what)
			}
		}
	}
}

func redactString(t *testing.T, s string) (string, []Finding) {
	t.Helper()
	var out bytes.Buffer
	findings, err := RedactText(&out, strings.NewReader(s))
	if err != nil {
		t.Fatalf("RedactText: %v", err)
	}
	return out.String(), findings
}

func ruleIDs(findings []Finding) []string {
	ids := make([]string, len(findings))
	for i, f := range findings {
		ids[i] = f.Rule
	}
	return ids
}
