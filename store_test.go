package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const testKey = "masterkey"

func newBareRemote(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "remote.git")
	if out, err := exec.Command("git", "init", "--bare", dir).CombinedOutput(); err != nil {
		t.Skipf("git not available: %v %s", err, out)
	}
	return dir
}

func useHome(t *testing.T) {
	t.Helper()
	t.Setenv("VSTORE_HOME", t.TempDir())
}

func storeFile(t *testing.T, rel string) string {
	t.Helper()
	sp, err := GetStorePath()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(sp, filepath.FromSlash(rel))
}

func TestEmptyRemoteSetGetAndSecondClone(t *testing.T) {
	remote := newBareRemote(t)
	useHome(t)
	if err := SyncStore(remote); err != nil {
		t.Fatalf("sync on empty remote: %v", err)
	}
	path := storeFile(t, "credentials/gmail")
	if err := StoreSetValue(path, "/login", "a@b.c", testKey, remote); err != nil {
		t.Fatalf("set: %v", err)
	}
	if err := StoreSetValue(path, "/nested/x", "1", testKey, remote); err != nil {
		t.Fatalf("set nested: %v", err)
	}
	if v, err := StoreGetValue(path, "/login", testKey); err != nil || v != "a@b.c" {
		t.Fatalf("get: expected a@b.c, got %q, %v", v, err)
	}
	// Non-string value: returned as JSON, no panic.
	if v, err := StoreGetValue(path, "/nested", testKey); err != nil || v != `{"x":"1"}` {
		t.Fatalf("get nested: expected {\"x\":\"1\"}, got %q, %v", v, err)
	}
	// Missing key: error, no panic.
	if _, err := StoreGetValue(path, "/missing", testKey); err == nil {
		t.Fatal("expected error for missing key")
	}

	// A second machine clones and sees the value.
	useHome(t)
	if err := SyncStore(remote); err != nil {
		t.Fatalf("clone: %v", err)
	}
	if v, err := StoreGetValue(storeFile(t, "credentials/gmail"), "/login", testKey); err != nil || v != "a@b.c" {
		t.Fatalf("get after clone: expected a@b.c, got %q, %v", v, err)
	}

	// Remove is pushed.
	p := storeFile(t, "credentials/gmail")
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if err := StoreUpdateRemote(p, remote); err != nil {
		t.Fatalf("remove: %v", err)
	}
	useHome(t)
	if err := SyncStore(remote); err != nil {
		t.Fatalf("third clone: %v", err)
	}
	if exists, _ := PathExists(storeFile(t, "credentials/gmail")); exists {
		t.Fatal("expected file removed on remote")
	}
}

func TestPushFailureIsRetriedOnNextSync(t *testing.T) {
	remote := newBareRemote(t)
	useHome(t)
	if err := SyncStore(remote); err != nil {
		t.Fatal(err)
	}
	path := storeFile(t, "a")
	if err := StoreSetValue(path, "/k", "v1", testKey, remote); err != nil {
		t.Fatal(err)
	}
	// Remote unreachable: commit stays local.
	hidden := remote + ".hidden"
	if err := os.Rename(remote, hidden); err != nil {
		t.Fatal(err)
	}
	if err := StoreSetValue(path, "/k", "v2", testKey, remote); !errors.Is(err, ErrNotPushed) {
		t.Fatalf("expected ErrNotPushed, got %v", err)
	}
	if err := os.Rename(hidden, remote); err != nil {
		t.Fatal(err)
	}
	if err := SyncStore(remote); err != nil {
		t.Fatalf("sync should push pending commit: %v", err)
	}
	useHome(t)
	if err := SyncStore(remote); err != nil {
		t.Fatal(err)
	}
	if v, err := StoreGetValue(storeFile(t, "a"), "/k", testKey); err != nil || v != "v2" {
		t.Fatalf("expected v2 on remote, got %q, %v", v, err)
	}
}

func TestFailedCloneLeavesNothing(t *testing.T) {
	useHome(t)
	missing := filepath.Join(t.TempDir(), "nope.git")
	if err := SyncStore(missing); err == nil {
		t.Fatal("expected clone error")
	}
	repoPath, _ := GetRepoPath()
	if exists, _ := PathExists(repoPath); exists {
		t.Fatal("expected no repo folder after failed clone")
	}
}

func TestCleanObjectPath(t *testing.T) {
	ok := map[string]string{
		"a/b": "a/b", `a\b`: "a/b", "./a": "a", "a/../b": "b", "a//b/": "a/b",
		"e\u0301cole": "\u00e9cole", // NFD input stored as NFC
		"my file.txt": "my file.txt", "console": "console", "icon/x": "icon/x",
	}
	for in, want := range ok {
		if got, err := CleanObjectPath(in); err != nil || got != want {
			t.Errorf("CleanObjectPath(%q): expected %q, got %q, %v", in, want, got, err)
		}
	}
	for _, in := range []string{
		"", " ", ".", "..", "../x", `..\x`, "a/../../x", "/etc/x", `\x`, `C:\x`, "C:x",
		"foo:bar", "a<b", "a>b", `a"b`, "a|b", "a?b", "a*b", "a\tb",
		"note.", "trail ", " lead", "a./b",
		"con", "CON", "con.d/x", "nul.txt", "Com1", "lpt9/x",
		".DS_Store", "a/.hidden", "desktop.ini", "Thumbs.db",
	} {
		if _, err := CleanObjectPath(in); err == nil {
			t.Errorf("CleanObjectPath(%q): expected error", in)
		}
	}
}

func TestResolveObjectPath(t *testing.T) {
	useHome(t)
	sp, _ := GetStorePath()
	for _, f := range []string{"credentials/gmail", "credentials/bankofamerica", "credentials/bankwest"} {
		os.MkdirAll(filepath.Dir(filepath.Join(sp, f)), 0700)
		os.WriteFile(filepath.Join(sp, filepath.FromSlash(f)), []byte("x"), 0600)
	}
	noSelect := func(string, []string, bool) (string, error) {
		t.Fatal("selector should not be called")
		return "", nil
	}
	pick := func(answer string) Selector {
		return func(target string, c []string, allowNew bool) (string, error) {
			if answer == "new" {
				if !allowNew {
					t.Fatal("expected new-file option")
				}
				return target, nil
			}
			return answer, nil
		}
	}
	cases := []struct {
		in        string
		mustExist bool
		sel       Selector
		want      string
		wantErr   bool
	}{
		{"credentials/gmail", true, noSelect, "credentials/gmail", false}, // exact
		{"gmail", true, noSelect, "credentials/gmail", false},             // single fuzzy match on read
		{"nomatch", true, noSelect, "", true},                             // read of missing file
		{"bank", true, pick("credentials/bankwest"), "credentials/bankwest", false},
		{"brandnew", false, noSelect, "brandnew", false}, // set, no match: create
		{"gmail", false, pick("new"), "gmail", false},    // set, one match: asks
	}
	for _, c := range cases {
		got, err := ResolveObjectPath(c.in, c.mustExist, c.sel)
		if c.wantErr {
			if err == nil {
				t.Errorf("%q: expected error", c.in)
			}
			continue
		}
		want := filepath.Join(sp, filepath.FromSlash(c.want))
		if err != nil || got != want {
			t.Errorf("%q: expected %q, got %q, %v", c.in, want, got, err)
		}
	}
}

// git CLI writes objects read-only; a later commit that reuses one must not fail.
func TestCommitWithReadOnlyObjects(t *testing.T) {
	remote := newBareRemote(t)
	useHome(t)
	if err := SyncStore(remote); err != nil {
		t.Fatal(err)
	}
	if err := StoreSetValue(storeFile(t, "a/x"), "/k", "1", testKey, remote); err != nil {
		t.Fatal(err)
	}
	if err := StoreSetValue(storeFile(t, "b/y"), "/k", "1", testKey, remote); err != nil {
		t.Fatal(err)
	}
	repoPath, _ := GetRepoPath()
	filepath.Walk(filepath.Join(repoPath, ".git", "objects"), func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			os.Chmod(p, 0444)
		}
		return nil
	})
	// Tree of b/ is unchanged and gets rewritten by go-git.
	if err := StoreSetValue(storeFile(t, "a/x"), "/k", "2", testKey, remote); err != nil {
		t.Fatalf("set with read-only objects: %v", err)
	}
}

// Case variants of existing files and folders map to the stored spelling.
func TestResolveIgnoresCase(t *testing.T) {
	useHome(t)
	sp, _ := GetStorePath()
	os.MkdirAll(filepath.Join(sp, "credentials"), 0700)
	os.WriteFile(filepath.Join(sp, "credentials", "gmail"), []byte("x"), 0600)
	os.WriteFile(filepath.Join(sp, "note"), []byte("x"), 0600)
	newSel := func(target string, _ []string, allowNew bool) (string, error) { return target, nil }
	cases := []struct{ in, want string }{
		{"Credentials/Gmail", "credentials/gmail"}, // existing file
		{"CREDENTIALS/new", "credentials/new"},     // new file in existing folder
		{"Other/new", "Other/new"},                 // new folder keeps typed spelling
	}
	for _, c := range cases {
		got, err := ResolveObjectPath(c.in, false, newSel)
		want := filepath.Join(sp, filepath.FromSlash(c.want))
		if err != nil || got != want {
			t.Errorf("%q: expected %q, got %q, %v", c.in, want, got, err)
		}
	}
	for _, in := range []string{"credentials", "note/x"} { // folder used as file, file as folder
		if _, err := ResolveObjectPath(in, false, newSel); err == nil {
			t.Errorf("%q: expected error", in)
		}
	}
}

func TestListSkipsSystemFiles(t *testing.T) {
	useHome(t)
	sp, _ := GetStorePath()
	for _, f := range []string{"a/x", "a/.DS_Store", "a/desktop.ini", "Thumbs.db", ".hidden/y"} {
		os.MkdirAll(filepath.Dir(filepath.Join(sp, filepath.FromSlash(f))), 0700)
		os.WriteFile(filepath.Join(sp, filepath.FromSlash(f)), []byte("x"), 0600)
	}
	files, err := ListStoreFiles()
	if err != nil || len(files) != 1 || files[0] != "a/x" {
		t.Errorf("expected [a/x], got %q, %v", files, err)
	}
}

// Writing a case variant through the full set path keeps a single git entry.
func TestSetCaseVariantKeepsOneGitEntry(t *testing.T) {
	remote := newBareRemote(t)
	useHome(t)
	SyncStore(remote)
	newSel := func(target string, _ []string, _ bool) (string, error) { return target, nil }
	for _, in := range []string{"credentials/gmail", "Credentials/Gmail", "CREDENTIALS/other"} {
		p, err := ResolveObjectPath(in, false, newSel)
		if err != nil {
			t.Fatal(err)
		}
		if err = StoreSetValue(p, "/k", "v", testKey, remote); err != nil {
			t.Fatal(err)
		}
	}
	repoPath, _ := GetRepoPath()
	out, err := exec.Command("git", "-C", repoPath, "ls-files").Output()
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(out)); got != "store/credentials/gmail\nstore/credentials/other" {
		t.Errorf("expected two lower-case entries, got:\n%s", got)
	}
}

func TestNormalizePointer(t *testing.T) {
	ok := map[string]string{"/login": "/login", "login": "/login", "a/b": "/a/b", "": ""}
	for in, want := range ok {
		if got, err := NormalizePointer(in); err != nil || got != want {
			t.Errorf("NormalizePointer(%q): expected %q, got %q, %v", in, want, got, err)
		}
	}
	if _, err := NormalizePointer("C:/Program Files/Git/login"); err == nil {
		t.Error("expected error for Git Bash rewritten pointer")
	}
}
