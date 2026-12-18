package privacy

import (
	"bytes"
	"errors"
	"io"
	"math/rand/v2"
	"strings"
	"testing"
)

func TestTextKeepsLineEndings(t *testing.T) {
	in := "a\r\nTOKEN=" + password() + "\r\n\r\nlast " + githubToken()
	got, _ := redactString(t, in)
	want := "a\r\nTOKEN=[REDACTED:secret-assignment]\r\n\r\nlast [REDACTED:github-token]"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestTextLimits(t *testing.T) {
	long := strings.Repeat("a", maxLine)
	tests := []struct {
		name string
		in   string
		want Reason
	}{
		{"line at the bound", long + "\n", ""},
		{"line at the bound with CRLF", long + "\r\n", ""},
		{"last line at the bound", "x\n" + long, ""},
		{"line over the bound", long + "a\n", LineTooLong},
		{"line over the bound by CR without LF", long + "\r", LineTooLong},
		{"line far over the bound", long + long + "\n", LineTooLong},
		{"invalid UTF-8", "ok\nbad \xff byte\n", NotText},
		{"NUL byte", "ok\nnul \x00 byte", NotText},
		{"truncated rune", "ok \xe2\x82", NotText},
		{"empty", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			_, err := RedactText(&out, strings.NewReader(tt.in))
			if tt.want == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if out.String() != tt.in {
					t.Fatal("scannable unit without findings changed")
				}
				return
			}
			var u *UnscannableError
			if !errors.As(err, &u) || u.Reason != tt.want {
				t.Fatalf("error = %v, want reason %s", err, tt.want)
			}
		})
	}
}

// lines yields size bytes of short lines without reading them into memory.
// lines yields left bytes of 1 MiB lines without holding them in memory.
type lines struct{ left, read int64 }

var linesBlock = []byte(strings.Repeat("a", 1<<20-1) + "\n")

func (l *lines) Read(p []byte) (int, error) {
	if l.left == 0 {
		return 0, io.EOF
	}
	off := l.read % int64(len(linesBlock))
	n := copy(p[:min(int64(len(p)), l.left)], linesBlock[off:])
	l.left -= int64(n)
	l.read += int64(n)
	return n, nil
}

func TestUnitSizeLimit(t *testing.T) {
	read := func(size int64) error {
		in := newLineReader(&lines{left: size})
		for {
			if _, err := in.next(); err != nil {
				if errors.Is(err, io.EOF) {
					return nil
				}
				return err
			}
		}
	}
	if err := read(maxUnit); err != nil {
		t.Fatalf("unit at the bound: %v", err)
	}
	var u *UnscannableError
	if err := read(maxUnit + 1); !errors.As(err, &u) || u.Reason != TooLarge {
		t.Fatalf("unit over the bound: %v", err)
	}
}

func TestUnscannableErrorIsContentFree(t *testing.T) {
	in := githubToken() + " \x00"
	_, err := RedactText(io.Discard, strings.NewReader(in))
	if err == nil {
		t.Fatal("expected an error")
	}
	assertNoLeak(t, "error", []byte(err.Error()))
}

func TestScanTextMatchesRedaction(t *testing.T) {
	in := "PASSWORD=Zq8Wm3Xr" + keyBlock("RSA PRIVATE KEY", keyMaterial()) + "Tq7Lm2Xv9Pw\n" + awsKey()
	_, redacted := redactString(t, in)
	scanned, err := ScanText(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	if len(scanned) != len(redacted) {
		t.Fatalf("scan found %v, redaction %v", ruleIDs(scanned), ruleIDs(redacted))
	}
	for i := range scanned {
		if scanned[i] != redacted[i] {
			t.Fatalf("finding %d: scan %+v, redaction %+v", i, scanned[i], redacted[i])
		}
	}
}

// pieces combines into inputs that exercise overlaps, markers, and repeated
// passes. Concatenation can glue them into new forms, which is the point.
func pieces() []string {
	return []string{
		awsKey(), googleKey(), githubToken(), gitlabToken(), "gh" + "p_" + strings.Repeat("a", 36),
		"-----BEGIN RSA PRIVATE KEY-----", "-----END RSA PRIVATE KEY-----", "-----BEGIN PRIVATE KEY-----",
		"-----END PRIVATE KEY-----", keyMaterial(), "Bearer ", "bearer\t", bearerValue(),
		"https://user:", "@host.example", "PASSWORD=", "token: ", "\"api_key\": \"", "x/", "$",
		password(), "abcdefgh", "[REDACTED:github-token]", "[REDACTED:private-key-block,secret-assignment]",
		"[REDACTED:", "]", ",", " ", "\n", "\r\n", "\t", "=", ":", "'", "\"", "é", "_", "-",
	}
}

func randomInput(r *rand.Rand, parts []string) string {
	var b strings.Builder
	for range r.IntN(40) {
		b.WriteString(parts[r.IntN(len(parts))])
	}
	return b.String()
}

func TestRedactionConvergesAndIsDeterministic(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	parts := pieces()
	for range 3000 {
		in := randomInput(r, parts)
		out1, f1 := redactString(t, in)
		out2, f2 := redactString(t, in)
		if out1 != out2 || len(f1) != len(f2) {
			t.Fatalf("not deterministic for %q", in)
		}
		if _, again := redactString(t, out1); len(again) != 0 {
			t.Fatalf("rescan of %q found %v", out1, ruleIDs(again))
		}
		for _, f := range f1 {
			if f.Line < 1 || f.Line > int64(strings.Count(in, "\n"))+1 {
				t.Fatalf("finding line %d outside the unit %q", f.Line, in)
			}
		}
	}
}

func FuzzRedactText(f *testing.F) {
	r := rand.New(rand.NewPCG(3, 4))
	parts := pieces()
	for range 20 {
		f.Add(randomInput(r, parts))
	}
	f.Fuzz(func(t *testing.T, in string) {
		var out bytes.Buffer
		if _, err := RedactText(&out, strings.NewReader(in)); err != nil {
			return
		}
		again, err := ScanText(bytes.NewReader(out.Bytes()))
		if err != nil || len(again) != 0 {
			t.Fatalf("rescan: %v %v", err, ruleIDs(again))
		}
	})
}

func BenchmarkRedactText(b *testing.B) {
	line := strings.Repeat("the token secret bearer https://x.example/ AKIA ghp_ api-key: x ", 1<<14) + "\n"
	in := strings.Repeat(line, 8<<20/len(line))
	b.SetBytes(int64(len(in)))
	for b.Loop() {
		if _, err := RedactText(io.Discard, strings.NewReader(in)); err != nil {
			b.Fatal(err)
		}
	}
}
