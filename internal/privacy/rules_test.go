package privacy

import (
	"slices"
	"strings"
	"testing"
)

func TestRules(t *testing.T) {
	gh := githubToken()
	tests := []struct {
		name  string
		in    string
		want  string
		rules []string
	}{
		// aws-access-key-id
		{"aws AKIA", "id=" + awsKey() + "\n", "id=[REDACTED:aws-access-key-id]\n", []string{"aws-access-key-id"}},
		{"aws ASIA", "x " + "AS" + "IA" + body(16, upperDigits), "x [REDACTED:aws-access-key-id]", []string{"aws-access-key-id"}},
		{"aws body too short", "x " + "AKIA" + body(15, upperDigits) + " y", "", nil},
		{"aws followed by lowercase", "x " + awsKey() + "q", "", nil},
		{"aws preceded by alphabet", "x" + awsKey(), "", nil},
		{"aws lowercase body", "x AKIA" + strings.ToLower(body(16, upperDigits)), "", nil},
		{"aws too long", "x " + awsKey() + "Q", "", nil},

		// google-api-key
		{"google", "k: " + googleKey(), "k: [REDACTED:google-api-key]", []string{"google-api-key"}},
		{"google too short", "k: AIza" + body(34, alnum), "", nil},
		{"google followed by dash", "k: " + googleKey() + "-", "", nil},
		{"google preceded by underscore", "_" + googleKey(), "", nil},

		// github-token
		{"github ghp", "t " + gh, "t [REDACTED:github-token]", []string{"github-token"}},
		{"github gho", "gh" + "o_" + body(36, alnum), "[REDACTED:github-token]", []string{"github-token"}},
		{"github ghu", "gh" + "u_" + body(40, alnum), "[REDACTED:github-token]", []string{"github-token"}},
		{"github ghs", "gh" + "s_" + body(36, alnum), "[REDACTED:github-token]", []string{"github-token"}},
		{"github ghr", "gh" + "r_" + body(255, alnum), "[REDACTED:github-token]", []string{"github-token"}},
		{"github pat", "github" + "_pat_" + body(22, alnum+"_"), "[REDACTED:github-token]", []string{"github-token"}},
		{"github body too short", "gh" + "p_" + body(35, alnum), "", nil},
		{"github body too long", "gh" + "p_" + body(256, alnum), "", nil},
		{"github unknown kind", "gh" + "x_" + body(36, alnum), "", nil},
		{"github embedded", "x" + gh, "", nil},
		{"github pat too short", "github" + "_pat_" + body(21, alnum), "", nil},
		{"github legacy hex not detected", "token " + body(40, "0123456789abcdef"), "", nil},

		// gitlab-token
		{"gitlab", "GL " + gitlabToken(), "GL [REDACTED:gitlab-token]", []string{"gitlab-token"}},
		{"gitlab too short", "gl" + "pat-" + body(19, alnum), "", nil},
		{"gitlab embedded", "-" + gitlabToken(), "", nil},

		// private-key-block
		{
			"key block", "a\n" + keyBlock("RSA PRIVATE KEY", keyMaterial()) + "\nb\n",
			"a\n[REDACTED:private-key-block]\nb\n", []string{"private-key-block"},
		},
		{
			"pgp key block", keyBlock("PGP PRIVATE KEY BLOCK", keyMaterial()),
			"[REDACTED:private-key-block]", []string{"private-key-block"},
		},
		{
			"bare private key", "x " + keyBlock("PRIVATE KEY", keyMaterial()) + " y",
			"x [REDACTED:private-key-block] y", []string{"private-key-block"},
		},
		{
			"end marker on begin line", "-----BEGIN EC PRIVATE KEY----- " + keyMaterial() + " -----END EC PRIVATE KEY----- tail",
			"[REDACTED:private-key-block] tail", []string{"private-key-block"},
		},
		{
			"unterminated key block", "a\n-----BEGIN RSA PRIVATE KEY-----\n" + keyMaterial() + "\nmore\n",
			"a\n[REDACTED:private-key-block]", []string{"private-key-block"},
		},
		{
			"mismatched end marker is unterminated", "-----BEGIN RSA PRIVATE KEY-----\n" + keyMaterial() + "\n-----END EC PRIVATE KEY-----\nz",
			"[REDACTED:private-key-block]", []string{"private-key-block"},
		},
		{"public key", keyBlock("PUBLIC KEY", "abc"), "", nil},
		{"lowercase begin", "-----begin rsa private key-----\nabc", "", nil},

		// bearer-token
		{"bearer", "Authorization: Bearer " + bearerValue(), "Authorization: Bearer [REDACTED:bearer-token]", []string{"bearer-token"}},
		{"bearer lowercase tab", "bearer\t" + bearerValue() + "\n", "bearer\t[REDACTED:bearer-token]\n", []string{"bearer-token"}},
		{"bearer short", "Bearer " + body(15, alnum), "", nil},
		{"bearer no space", "Bearer" + bearerValue(), "", nil},

		// url-credentials
		{"url", "db postgres://app:" + password() + "@db.example/x", "db postgres://app:[REDACTED:url-credentials]@db.example/x", []string{"url-credentials"}},
		{"url empty user", "redis://:" + password() + "@cache.example", "redis://:[REDACTED:url-credentials]@cache.example", []string{"url-credentials"}},
		{"url short password", "https://u:p@host.example", "https://u:[REDACTED:url-credentials]@host.example", []string{"url-credentials"}},
		{"url without password", "https://user@host.example/a", "", nil},
		{"url port not password", "https://host.example:8080/a@b", "", nil},

		// secret-assignment
		{"env", "DB_PASSWORD=" + password() + "\n", "DB_PASSWORD=[REDACTED:secret-assignment]\n", []string{"secret-assignment"}},
		{"yaml quoted", "api-key: \"" + password() + "\"", "api-key: \"[REDACTED:secret-assignment]\"", []string{"secret-assignment"}},
		{"go assign", "client.secret := '" + password() + "'", "client.secret := '[REDACTED:secret-assignment]'", []string{"secret-assignment"}},
		{"json key in text unit", `{"api_key": "` + password() + `"}`, `{"api_key": "[REDACTED:secret-assignment]"}`, []string{"secret-assignment"}},
		{"case insensitive suffix", "GitHub_Token = " + password(), "GitHub_Token = [REDACTED:secret-assignment]", []string{"secret-assignment"}},
		{"entropy exactly 3", "TOKEN=abcdefgh", "TOKEN=[REDACTED:secret-assignment]", []string{"secret-assignment"}},
		{"entropy 3 uniform 24", "TOKEN=" + strings.Repeat("abcdefgh", 3), "TOKEN=[REDACTED:secret-assignment]", []string{"secret-assignment"}},
		{"entropy below 3", "TOKEN=abcdefgg", "", nil},
		{"too short", "TOKEN=abcdefg", "", nil},
		{"low entropy", "PASSWORD=aaaaaaaaaaaaaaaa", "", nil},
		{"placeholder dollar", "PASSWORD=${DB_PASSWORD_VALUE}", "", nil},
		{"placeholder percent", "TOKEN=%TOKEN_VALUE_X%", "", nil},
		{"placeholder angle", "password: <your-password>", "", nil},
		{"placeholder brace", "secret={{ .Values.secret }}", "", nil},
		{"name not at end", "PASSWORD_FILE=" + password(), "", nil},
		{"kelvin sign is not a name character", "TO\u212aEN=" + password(), "", nil},
		{"long s is not a name character", "PA\u017f\u017fWORD=" + password(), "", nil},
		{"bearer with kelvin-free fold only", "BEARER " + bearerValue(), "BEARER [REDACTED:bearer-token]", []string{"bearer-token"}},
		{"value stops at whitespace", "SECRET=" + password() + " rest", "SECRET=[REDACTED:secret-assignment] rest", []string{"secret-assignment"}},
		{"no operator", "PASSWORD " + password(), "", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want := tt.want
			if tt.rules == nil {
				want = tt.in
			}
			got, findings := redactString(t, tt.in)
			if got != want {
				t.Errorf("output\n got %q\nwant %q", got, want)
			}
			if ids := ruleIDs(findings); !slices.Equal(ids, tt.rules) {
				t.Errorf("rules = %v, want %v", ids, tt.rules)
			}
			if _, again := redactString(t, got); len(again) != 0 {
				t.Errorf("rescan found %v", ruleIDs(again))
			}
		})
	}
}

// The test vectors listed in spec/REDACTION.md, test fixtures.
func TestSpecVectors(t *testing.T) {
	material := keyMaterial()
	block := keyBlock("RSA PRIVATE KEY", material)
	tests := []struct {
		name  string
		in    string
		want  string
		rules []string
	}{
		{
			"markers only are not a finding",
			"PASSWORD=[REDACTED:github-token][REDACTED:aws-access-key-id,secret-assignment]",
			"", nil,
		},
		{
			"low-entropy token after x/ redacts only the token",
			"PASSWORD=x/" + "gh" + "p_" + strings.Repeat("a", 36),
			"PASSWORD=x/[REDACTED:github-token]", []string{"github-token"},
		},
		{
			"text before a marker in a password is a finding",
			"https://user:[REDACTED:url-credentials]extra@host.example",
			"https://user:[REDACTED:url-credentials]@host.example", []string{"url-credentials"},
		},
		{
			"unknown rule id is not a valid marker",
			"https://user:[REDACTED:unknown-rule]@host.example",
			"https://user:[REDACTED:url-credentials]@host.example", []string{"url-credentials"},
		},
		{
			"ids out of table order are not a valid marker",
			"https://user:[REDACTED:secret-assignment,github-token]@host.example",
			"https://user:[REDACTED:url-credentials]@host.example", []string{"url-credentials"},
		},
		{
			"repeated id is not a valid marker",
			"https://user:[REDACTED:github-token,github-token]@host.example",
			"https://user:[REDACTED:url-credentials]@host.example", []string{"url-credentials"},
		},
		{
			"entropy is evaluated with markers removed",
			"TOKEN=[REDACTED:github-token]abcdefgh",
			"TOKEN=[REDACTED:secret-assignment]", []string{"secret-assignment"},
		},
		{
			"marker bytes add no length",
			"TOKEN=[REDACTED:github-token]abcdefg",
			"", nil,
		},
		{
			"overlap merges into one marker",
			"PASSWORD=Zq8Wm3Xr" + block + "\nnext\n",
			"PASSWORD=[REDACTED:private-key-block,secret-assignment]\nnext\n",
			[]string{"private-key-block", "secret-assignment"},
		},
		{
			"text after the key end marker is removed by a later pass",
			"PASSWORD=Zq8Wm3Xr" + block + "Tq7Lm2Xv9Pw\n",
			"PASSWORD=[REDACTED:secret-assignment]\n",
			[]string{"private-key-block", "secret-assignment", "secret-assignment"},
		},
		{
			"touching spans merge",
			block + githubToken() + "\n",
			"[REDACTED:github-token,private-key-block]\n",
			// The token is on the end marker's line, after the block's first.
			[]string{"private-key-block", "github-token"},
		},
		{
			"identical spans merge",
			"Bearer " + githubToken() + "\n",
			"Bearer [REDACTED:github-token,bearer-token]\n",
			[]string{"github-token", "bearer-token"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want := tt.want
			if tt.rules == nil {
				want = tt.in
			}
			got, findings := redactString(t, tt.in)
			if got != want {
				t.Errorf("output\n got %q\nwant %q", got, want)
			}
			if ids := ruleIDs(findings); !slices.Equal(ids, tt.rules) {
				t.Errorf("rules = %v, want %v", ids, tt.rules)
			}
			if _, again := redactString(t, got); len(again) != 0 {
				t.Errorf("rescan found %v", ruleIDs(again))
			}
		})
	}
}

func TestFindingLines(t *testing.T) {
	in := "a\n" + "PASSWORD=Zq8Wm3Xr" + keyBlock("RSA PRIVATE KEY", keyMaterial()) + "Tq7Lm2Xv9Pw\n" +
		"x " + githubToken() + "\r\n" + "Bearer " + bearerValue()
	got, findings := redactString(t, in)
	want := "a\nPASSWORD=[REDACTED:secret-assignment]\nx [REDACTED:github-token]\r\nBearer [REDACTED:bearer-token]"
	if got != want {
		t.Fatalf("output\n got %q\nwant %q", got, want)
	}
	type loc struct {
		line int64
		rule string
	}
	var locs []loc
	for _, f := range findings {
		locs = append(locs, loc{f.Line, f.Rule})
	}
	wantLocs := []loc{
		{2, "private-key-block"}, {2, "secret-assignment"}, {2, "secret-assignment"},
		{5, "github-token"}, {6, "bearer-token"},
	}
	if !slices.Equal(locs, wantLocs) {
		t.Fatalf("locations = %v, want %v", locs, wantLocs)
	}
}

func TestKeyBlockWindow(t *testing.T) {
	begin := "-----BEGIN RSA PRIVATE KEY-----"
	end := "-----END RSA PRIVATE KEY-----"
	filler := func(n int) string { return strings.Repeat("A\n", n/2) + strings.Repeat("B", n%2) }
	// The complete end marker ends exactly 64 KiB after the begin marker.
	fits := begin + filler(maxKeyBlock-len(end)) + end + "\nafter\n"
	got, _ := redactString(t, fits)
	if got != "[REDACTED:private-key-block]\nafter\n" {
		t.Fatalf("block within window not delimited: %q", got[:min(len(got), 80)])
	}
	// One byte further and the block is unterminated.
	over := begin + filler(maxKeyBlock-len(end)+1) + end + "\nafter " + githubToken() + "\n"
	got, findings := redactString(t, over)
	if got != "[REDACTED:github-token,private-key-block]" {
		t.Fatalf("unterminated block: %q", got[:min(len(got), 80)])
	}
	if ids := ruleIDs(findings); !slices.Equal(ids, []string{"private-key-block", "github-token"}) {
		t.Fatalf("rules = %v", ids)
	}
	if findings[1].Line != int64(strings.Count(over, "\n")) {
		t.Fatalf("token line = %d", findings[1].Line)
	}
}

func TestEntropyThreshold(t *testing.T) {
	tests := []struct {
		value string
		want  bool
	}{
		{"abcdefgh", true},
		{strings.Repeat("abcdefgh", 3), true},
		{strings.Repeat("abcdefgh", 1000), true},
		{"abcdefgg", false},
		{"aaaaaaaa", false},
		{"abcdefghabcdefgg", false},
		{"abcdefghi", true},
	}
	for _, tt := range tests {
		if got := highEntropy(tt.value); got != tt.want {
			t.Errorf("highEntropy(%q) = %v, want %v", tt.value, got, tt.want)
		}
	}
}
