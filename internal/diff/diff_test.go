package diff

import (
	"bytes"
	"crypto/sha1"
	"fmt"
	"strings"
	"testing"

	"github.com/erga-sh/erga/internal/storage"
)

// blobID returns the id Git gives content as a blob.
func blobID(content string) storage.ID {
	h := sha1.New()
	fmt.Fprintf(h, "blob %d\x00%s", len(content), content)
	return storage.ID(fmt.Sprintf("%x", h.Sum(nil)))
}

// writeTests are single file changes and their output from git diff
// --no-color, recorded with Git 2.54.
var writeTests = []struct {
	name             string
	path             string
	change           storage.Change
	oldMode, newMode storage.FileMode
	old, new         string
	want             string
}{
	{
		name:    "modified with function context",
		path:    "main.go",
		change:  storage.Modified,
		oldMode: storage.ModeRegular,
		old: `package main

import "fmt"

func main() {
	fmt.Println("1")
	fmt.Println("2")
	fmt.Println("3")
	fmt.Println("4")
	fmt.Println("5")
	fmt.Println("6")
	fmt.Println("7")
	fmt.Println("8")
}
`,
		newMode: storage.ModeRegular,
		new: `package main

import "fmt"

func main() {
	fmt.Println("1")
	fmt.Println("2")
	fmt.Println("3")
	fmt.Println("4")
	fmt.Println("5")
	fmt.Println("six")
	fmt.Println("7")
	fmt.Println("8")
}
`,
		want: `diff --git a/main.go b/main.go
index 0b07ee3..68e3b98 100644
--- a/main.go
+++ b/main.go
@@ -8,7 +8,7 @@ func main() {
 	fmt.Println("3")
 	fmt.Println("4")
 	fmt.Println("5")
-	fmt.Println("6")
+	fmt.Println("six")
 	fmt.Println("7")
 	fmt.Println("8")
 }
`,
	},
	{
		name:    "added",
		path:    "plan.md",
		change:  storage.Added,
		newMode: storage.ModeRegular,
		new: `- [ ] one
- [ ] two
`,
		want: `diff --git a/plan.md b/plan.md
new file mode 100644
index 0000000..0f4776c
--- /dev/null
+++ b/plan.md
@@ -0,0 +1,2 @@
+- [ ] one
+- [ ] two
`,
	},
	{
		name:    "deleted",
		path:    "plan.md",
		change:  storage.Deleted,
		oldMode: storage.ModeRegular,
		old: `- [ ] one
- [ ] two
`,
		want: `diff --git a/plan.md b/plan.md
deleted file mode 100644
index 0f4776c..0000000
--- a/plan.md
+++ /dev/null
@@ -1,2 +0,0 @@
-- [ ] one
-- [ ] two
`,
	},
	{
		name:    "added empty",
		path:    "empty",
		change:  storage.Added,
		newMode: storage.ModeRegular,
		new:     ``,
		want: `diff --git a/empty b/empty
new file mode 100644
index 0000000..e69de29
`,
	},
	{
		name:    "deleted empty",
		path:    "empty",
		change:  storage.Deleted,
		oldMode: storage.ModeRegular,
		old:     ``,
		want: `diff --git a/empty b/empty
deleted file mode 100644
index e69de29..0000000
`,
	},
	{
		name:    "emptied",
		path:    "f",
		change:  storage.Modified,
		oldMode: storage.ModeRegular,
		old: `a
b
`,
		newMode: storage.ModeRegular,
		new:     ``,
		want: `diff --git a/f b/f
index 422c2b7..e69de29 100644
--- a/f
+++ b/f
@@ -1,2 +0,0 @@
-a
-b
`,
	},
	{
		name:    "filled",
		path:    "f",
		change:  storage.Modified,
		oldMode: storage.ModeRegular,
		old:     ``,
		newMode: storage.ModeRegular,
		new: `a
`,
		want: `diff --git a/f b/f
index e69de29..7898192 100644
--- a/f
+++ b/f
@@ -0,0 +1 @@
+a
`,
	},
	{
		name:    "newline added at end",
		path:    "f",
		change:  storage.Modified,
		oldMode: storage.ModeRegular,
		old: `a
b`,
		newMode: storage.ModeRegular,
		new: `a
b
`,
		want: `diff --git a/f b/f
index 0a207c0..422c2b7 100644
--- a/f
+++ b/f
@@ -1,2 +1,2 @@
 a
-b
\ No newline at end of file
+b
`,
	},
	{
		name:    "newline removed at end",
		path:    "f",
		change:  storage.Modified,
		oldMode: storage.ModeRegular,
		old: `a
b
`,
		newMode: storage.ModeRegular,
		new: `a
b`,
		want: `diff --git a/f b/f
index 422c2b7..0a207c0 100644
--- a/f
+++ b/f
@@ -1,2 +1,2 @@
 a
-b
+b
\ No newline at end of file
`,
	},
	{
		name:    "last line changed without newline",
		path:    "f",
		change:  storage.Modified,
		oldMode: storage.ModeRegular,
		old: `a
b`,
		newMode: storage.ModeRegular,
		new: `a
c`,
		want: `diff --git a/f b/f
index 0a207c0..817f660 100644
--- a/f
+++ b/f
@@ -1,2 +1,2 @@
 a
-b
\ No newline at end of file
+c
\ No newline at end of file
`,
	},
	{
		name:    "hunks merge across six lines",
		path:    "f",
		change:  storage.Modified,
		oldMode: storage.ModeRegular,
		old: `line 01
line 02
line 03
line 04
line 05
line 06
line 07
line 08
line 09
line 10
line 11
line 12
line 13
line 14
line 15
line 16
line 17
line 18
line 19
line 20
`,
		newMode: storage.ModeRegular,
		new: `line 01
line 02
LINE 03
line 04
line 05
line 06
line 07
line 08
line 09
LINE 10
line 11
line 12
line 13
line 14
line 15
line 16
line 17
line 18
line 19
line 20
`,
		want: `diff --git a/f b/f
index 036b411..8f5bfd2 100644
--- a/f
+++ b/f
@@ -1,13 +1,13 @@
 line 01
 line 02
-line 03
+LINE 03
 line 04
 line 05
 line 06
 line 07
 line 08
 line 09
-line 10
+LINE 10
 line 11
 line 12
 line 13
`,
	},
	{
		name:    "hunks split across seven lines",
		path:    "f",
		change:  storage.Modified,
		oldMode: storage.ModeRegular,
		old: `line 01
line 02
line 03
line 04
line 05
line 06
line 07
line 08
line 09
line 10
line 11
line 12
line 13
line 14
line 15
line 16
line 17
line 18
line 19
line 20
`,
		newMode: storage.ModeRegular,
		new: `line 01
line 02
LINE 03
line 04
line 05
line 06
line 07
line 08
line 09
line 10
LINE 11
line 12
line 13
line 14
line 15
line 16
line 17
line 18
line 19
line 20
`,
		want: `diff --git a/f b/f
index 036b411..f23301c 100644
--- a/f
+++ b/f
@@ -1,6 +1,6 @@
 line 01
 line 02
-line 03
+LINE 03
 line 04
 line 05
 line 06
@@ -8,7 +8,7 @@ line 07
 line 08
 line 09
 line 10
-line 11
+LINE 11
 line 12
 line 13
 line 14
`,
	},
	{
		name:    "binary modified",
		path:    "b.bin",
		change:  storage.Modified,
		oldMode: storage.ModeRegular,
		old:     "a\x00b",
		newMode: storage.ModeRegular,
		new:     "a\x00c",
		want: `diff --git a/b.bin b/b.bin
index 20b5be9..88f3700 100644
Binary files a/b.bin and b/b.bin differ
`,
	},
	{
		name:    "binary added",
		path:    "b.bin",
		change:  storage.Added,
		newMode: storage.ModeRegular,
		new:     "a\x00b",
		want: `diff --git a/b.bin b/b.bin
new file mode 100644
index 0000000..20b5be9
Binary files /dev/null and b/b.bin differ
`,
	},
	{
		name:    "mode only",
		path:    "run.sh",
		change:  storage.Modified,
		oldMode: storage.ModeRegular,
		old: `echo
`,
		newMode: storage.ModeExecutable,
		new: `echo
`,
		want: `diff --git a/run.sh b/run.sh
old mode 100644
new mode 100755
`,
	},
	{
		name:    "mode and content",
		path:    "run.sh",
		change:  storage.Modified,
		oldMode: storage.ModeRegular,
		old: `echo
`,
		newMode: storage.ModeExecutable,
		new: `echo hi
`,
		want: `diff --git a/run.sh b/run.sh
old mode 100644
new mode 100755
index fa11a6a..8b2fe54
--- a/run.sh
+++ b/run.sh
@@ -1 +1 @@
-echo
+echo hi
`,
	},
	{
		name:    "file becomes symlink",
		path:    "link",
		change:  storage.Modified,
		oldMode: storage.ModeRegular,
		old: `target
`,
		newMode: storage.ModeSymlink,
		new:     `target`,
		want: `diff --git a/link b/link
deleted file mode 100644
index eb5a316..0000000
--- a/link
+++ /dev/null
@@ -1 +0,0 @@
-target
diff --git a/link b/link
new file mode 120000
index 0000000..1de5659
--- /dev/null
+++ b/link
@@ -0,0 +1 @@
+target
\ No newline at end of file
`,
	},
	{
		name:    "path with space",
		path:    "my notes.md",
		change:  storage.Modified,
		oldMode: storage.ModeRegular,
		old: `a
`,
		newMode: storage.ModeRegular,
		new: `b
`,
		want: "diff --git a/my notes.md b/my notes.md\nindex 7898192..6178079 100644\n--- a/my notes.md\t\n+++ b/my notes.md\t\n@@ -1 +1 @@\n-a\n+b\n",
	},
	{
		name:    "path that needs quoting",
		path:    "café \"q\".md",
		change:  storage.Modified,
		oldMode: storage.ModeRegular,
		old: `a
`,
		newMode: storage.ModeRegular,
		new: `b
`,
		want: "diff --git \"a/caf\\303\\251 \\\"q\\\".md\" \"b/caf\\303\\251 \\\"q\\\".md\"\nindex 7898192..6178079 100644\n--- \"a/caf\\303\\251 \\\"q\\\".md\"\t\n+++ \"b/caf\\303\\251 \\\"q\\\".md\"\t\n@@ -1 +1 @@\n-a\n+b\n",
	},
	{
		name:    "long function line",
		path:    "f",
		change:  storage.Modified,
		oldMode: storage.ModeRegular,
		old:     "Section xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx   \n\tbody 1\n\tbody 2\n\tbody 3\n\tbody 4\n\tbody 5\n\tbody 6\n\tbody 7\n",
		newMode: storage.ModeRegular,
		new:     "Section xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx   \n\tbody 1\n\tbody 2\n\tbody 3\n\tbody 4\n\tbody 5\n\tbody 6\n\tBODY 7\n",
		want: `diff --git a/f b/f
index 3f3dcbf..24ec285 100644
--- a/f
+++ b/f
@@ -5,4 +5,4 @@ Section xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx
 	body 4
 	body 5
 	body 6
-	body 7
+	BODY 7
`,
	},
	{
		// Git trims only spaces, tabs, and line endings from a function line
		name:    "function line ends in form feed",
		path:    "f",
		change:  storage.Modified,
		oldMode: storage.ModeRegular,
		old:     "Section\f\v \n\tbody 1\n\tbody 2\n\tbody 3\n\tbody 4\n\tbody 5\n\tbody 6\n\tbody 7\n",
		newMode: storage.ModeRegular,
		new:     "Section\f\v \n\tbody 1\n\tbody 2\n\tbody 3\n\tbody 4\n\tbody 5\n\tbody 6\n\tBODY 7\n",
		want:    "diff --git a/f b/f\nindex 8f846c3..5ee4221 100644\n--- a/f\n+++ b/f\n@@ -5,4 +5,4 @@ Section\f\v\n \tbody 4\n \tbody 5\n \tbody 6\n-\tbody 7\n+\tBODY 7\n",
	},
	{
		name:    "insertion slides down",
		path:    "f",
		change:  storage.Modified,
		oldMode: storage.ModeRegular,
		old: `A
C
`,
		newMode: storage.ModeRegular,
		new: `A
B
A
C
`,
		want: `diff --git a/f b/f
index 8ec30d8..58a9c2c 100644
--- a/f
+++ b/f
@@ -1,2 +1,4 @@
 A
+B
+A
 C
`,
	},
	{
		name:    "replacement stays paired",
		path:    "f",
		change:  storage.Modified,
		oldMode: storage.ModeRegular,
		old: `intro
## step
## step
`,
		newMode: storage.ModeRegular,
		new: `intro
note
## step
`,
		want: `diff --git a/f b/f
index 0d1db72..8ac225e 100644
--- a/f
+++ b/f
@@ -1,3 +1,3 @@
 intro
-## step
+note
 ## step
`,
	},
	{
		name:    "crlf",
		path:    "f",
		change:  storage.Modified,
		oldMode: storage.ModeRegular,
		old:     "a\r\nb\r\n",
		newMode: storage.ModeRegular,
		new:     "a\r\nc\r\n",
		want:    "diff --git a/f b/f\nindex c30dea8..06c9c76 100644\n--- a/f\n+++ b/f\n@@ -1,2 +1,2 @@\n a\r\n-b\r\n+c\r\n",
	},
	{
		name:    "plan edits",
		path:    "plan.md",
		change:  storage.Modified,
		oldMode: storage.ModeRegular,
		old: `# plan

- [ ] step 1
- [ ] step 2
- [ ] step 3
- [ ] step 4
- [ ] step 5
- [ ] step 6
- [ ] step 7
- [ ] step 8
- [ ] step 9
- [ ] step 10
`,
		newMode: storage.ModeRegular,
		new: `# plan

- [x] step 1
- [ ] step 2
- [ ] step 3
- [ ] step 4
- [ ] step 5
- [ ] step 6
- [ ] step 7
- [x] step 8
- [ ] step 9
- [ ] step 10
- [ ] step 11
`,
		want: "diff --git a/plan.md b/plan.md\nindex edfdd69..5e0a50a 100644\n--- a/plan.md\n+++ b/plan.md\n@@ -1,12 +1,13 @@\n # plan\n \n-- [ ] step 1\n+- [x] step 1\n - [ ] step 2\n - [ ] step 3\n - [ ] step 4\n - [ ] step 5\n - [ ] step 6\n - [ ] step 7\n-- [ ] step 8\n+- [x] step 8\n - [ ] step 9\n - [ ] step 10\n+- [ ] step 11\n",
	},
}

func TestWrite(t *testing.T) {
	for _, tc := range writeTests {
		t.Run(tc.name, func(t *testing.T) {
			c := storage.FileChange{Path: tc.path, Change: tc.change}
			var before, after []byte
			if tc.change != storage.Added {
				c.Old = storage.FileEntry{Mode: tc.oldMode, ID: blobID(tc.old)}
				before = []byte(tc.old)
			}
			if tc.change != storage.Deleted {
				c.New = storage.FileEntry{Mode: tc.newMode, ID: blobID(tc.new)}
				after = []byte(tc.new)
			}
			var buf bytes.Buffer
			if err := Write(&buf, c, before, after); err != nil {
				t.Fatalf("Write: %v", err)
			}
			if got := buf.String(); got != tc.want {
				t.Errorf("Write =\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}

func TestWriteBinaryHasNoHunks(t *testing.T) {
	before := "line one\n\x00\nline two\n"
	after := "line one\n\x00\nline 2\n"
	c := storage.FileChange{
		Path: "data.bin", Change: storage.Modified,
		Old: storage.FileEntry{Mode: storage.ModeRegular, ID: blobID(before)},
		New: storage.FileEntry{Mode: storage.ModeRegular, ID: blobID(after)},
	}
	var buf bytes.Buffer
	if err := Write(&buf, c, []byte(before), []byte(after)); err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(buf.String(), "\n") {
		if strings.HasPrefix(line, "@@") || strings.HasPrefix(line, "---") || strings.HasPrefix(line, "+") || strings.HasPrefix(line, "-") {
			t.Errorf("binary diff has text line %q:\n%s", line, buf.String())
		}
	}
	if !strings.Contains(buf.String(), "Binary files a/data.bin and b/data.bin differ\n") {
		t.Errorf("binary diff =\n%s", buf.String())
	}
}

func TestIsBinary(t *testing.T) {
	for _, tc := range []struct {
		content string
		want    bool
	}{
		{"", false},
		{"text\n", false},
		{"caf\u00e9\n", false},
		{"a\x00b", true},
		// Git looks at the first 8000 bytes only
		{strings.Repeat("a", 7999) + "\x00", true},
		{strings.Repeat("a", 8000) + "\x00", false},
	} {
		if got := IsBinary([]byte(tc.content)); got != tc.want {
			t.Errorf("IsBinary(%.20q, %d bytes) = %v, want %v", tc.content, len(tc.content), got, tc.want)
		}
	}
}

func TestWriteRejectsMismatchedChanges(t *testing.T) {
	for _, c := range []storage.FileChange{
		{Path: "f", Change: storage.Unmodified},
		{Path: "f", Change: storage.Added},
		{Path: "", Change: storage.Added, New: storage.FileEntry{Mode: storage.ModeRegular, ID: blobID("")}},
	} {
		if err := Write(&bytes.Buffer{}, c, nil, nil); err == nil {
			t.Errorf("Write(%+v) succeeded", c)
		}
	}
}

func TestHunksBoundMatchingWork(t *testing.T) {
	// Matching every line in these two disjoint middles has quadratic cost.
	// Keep the shared edges and use a single replacement for the middle.
	const count = 3000
	var old, next strings.Builder
	for _, b := range []*strings.Builder{&old, &next} {
		b.WriteString("header\nkeep 1\nkeep 2\nkeep 3\nkeep 4\n")
	}
	for i := range count {
		fmt.Fprintf(&old, "old %d\n", i)
		fmt.Fprintf(&next, "new %d\n", i)
		if i == count/2 {
			old.WriteString("shared middle\n")
			next.WriteString("shared middle\n")
		}
	}
	for _, b := range []*strings.Builder{&old, &next} {
		b.WriteString("keep 5\nkeep 6\nkeep 7\nkeep 8\nfooter\n")
	}
	got := hunks([]byte(old.String()), []byte(next.String()))
	if len(got) != 1 || len(got[0].changes) != 1 {
		t.Fatalf("want a single bounded-work replacement, got %d hunks", len(got))
	}
	if want := (change{i1: 5, n1: count + 1, i2: 5, n2: count + 1}); got[0].changes[0] != want {
		t.Fatalf("replacement = %+v, want %+v", got[0].changes[0], want)
	}
}

func TestHunksRepeatAtSparseEditLimit(t *testing.T) {
	for _, inserts := range []int{sparseEditLimit, sparseEditLimit + 1} {
		t.Run(fmt.Sprint(inserts), func(t *testing.T) {
			var old, next strings.Builder
			for i := range 3000 {
				line := fmt.Sprintf("%d\n", i)
				old.WriteString(line)
				if i == 10 || i == 2990 {
					next.WriteString(strings.Repeat("inserted\n", inserts/2))
					if i == 2990 && inserts%2 != 0 {
						next.WriteString("one more\n")
					}
				}
				next.WriteString(line)
			}
			before, after := []byte(old.String()), []byte(next.String())
			render := func() (int, string) {
				var patch bytes.Buffer
				h := hunks(before, after)
				for _, item := range h {
					item.write(&patch)
				}
				return len(h), patch.String()
			}
			count, want := render()
			wantCount := 2
			if inserts > sparseEditLimit {
				wantCount = 1
			}
			if count != wantCount {
				t.Fatalf("got %d hunks, want %d", count, wantCount)
			}
			for range 3 {
				if _, got := render(); got != want {
					t.Fatal("same input produced a different patch at the edit limit")
				}
			}
		})
	}
}
