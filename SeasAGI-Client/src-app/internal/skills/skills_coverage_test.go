package skills

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// writeExecutable drops an executable stub script so PATH can be pointed at a
// deterministic fake for git/ln/cp without touching the real binaries.
func writeExecutable(t *testing.T, dir, name, content string) {
	if runtime.GOOS == "windows" {
		t.Skip("fake binaries are Unix shell scripts and cannot execute on Windows")
	}
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o755); err != nil {
		t.Fatalf("write stub %s: %v", name, err)
	}
}

// prependPath adds dir to the front of PATH for the duration of the test.
func prependPath(t *testing.T, dir string) {
	t.Helper()
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestLoadInvalidJSONKeepsExistingSkills(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "skills.json")
	if err := os.WriteFile(path, []byte("not-json"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	s := &Service{
		skills: []Skill{{Name: "keep"}},
		path:   path,
	}
	s.load()
	if len(s.skills) != 1 || s.skills[0].Name != "keep" {
		t.Fatalf("load should keep existing skills on unmarshal error, got %+v", s.skills)
	}
}

func TestLoadSuccess(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "skills.json")
	if err := os.WriteFile(path, []byte(`[{"name":"loaded","enabled":true}]`), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	s := &Service{path: path}
	s.load()
	if len(s.skills) != 1 || s.skills[0].Name != "loaded" {
		t.Fatalf("expected loaded skill, got %+v", s.skills)
	}
}

// TestPersistMkdirAllFailure covers the early return when the parent directory
// cannot be created because a regular file blocks the path.
func TestPersistMkdirAllFailure(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatalf("write blocker: %v", err)
	}
	s := &Service{skills: []Skill{{Name: "a"}}, path: filepath.Join(blocker, "skills.json")}
	s.persist() // must not panic; must return early
	if _, err := os.Stat(filepath.Join(blocker, "skills.json")); err == nil {
		t.Fatal("expected no file written")
	}
}

// TestPersistWriteFileFailure covers the early return when the temp file cannot
// be written because a directory occupies its name.
func TestPersistWriteFileFailure(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "skills.json.tmp"), 0o755); err != nil {
		t.Fatalf("mkdir tmp: %v", err)
	}
	s := &Service{skills: []Skill{{Name: "a"}}, path: filepath.Join(dir, "skills.json")}
	s.persist()
	if _, err := os.Stat(filepath.Join(dir, "skills.json")); !os.IsNotExist(err) {
		t.Fatalf("expected no manifest written, stat err=%v", err)
	}
}

// TestPersistRenameFailure exercises the final atomic rename failure path; the
// error is intentionally ignored, so the call must simply not panic.
func TestPersistRenameFailure(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "dest")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatalf("mkdir dest: %v", err)
	}
	s := &Service{skills: []Skill{{Name: "a"}}, path: dest}
	s.persist()
	if _, err := os.Stat(dest + ".tmp"); err != nil {
		t.Fatalf("expected tmp file to exist after failed rename: %v", err)
	}
}

func TestValidateGitHubRepoURL(t *testing.T) {
	valid := []string{
		"https://github.com/owner/repo",
		"https://github.com/owner/repo.git",
		"https://github.com/owner/repo/",
		"https://GitHub.com/owner/repo",
	}
	for _, u := range valid {
		if err := validateGitHubRepoURL(u); err != nil {
			t.Errorf("expected %q valid, got %v", u, err)
		}
	}
	invalid := []string{
		"",
		"-x",
		"https://user:pass@github.com/a/b",
		"http://github.com/a/b",
		"file:///etc",
		"https://evil.com/a/b",
		"https://github.com/only-owner",
		"https://github.com/a//b",
		"https://github.com/%zz",
	}
	for _, u := range invalid {
		if err := validateGitHubRepoURL(u); err == nil {
			t.Errorf("expected %q rejected", u)
		}
	}
}

func TestInstallFromGitHubSuccessAndUpdate(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	bin := t.TempDir()
	// Fake git: create the destination (last argument) as a directory.
	writeExecutable(t, bin, "git", "#!/bin/sh\nfor last; do :; done\nmkdir -p \"$last\"\n")
	prependPath(t, bin)

	svc := NewService()
	// Pre-create install path so the os.Stat/RemoveAll branch is exercised.
	installDir := filepath.Join(home, ".claude", "skills", "gh-skill")
	if err := os.MkdirAll(installDir, 0o755); err != nil {
		t.Fatalf("pre-create install dir: %v", err)
	}
	if err := svc.InstallFromGitHub("https://github.com/owner/repo", "gh-skill"); err != nil {
		t.Fatalf("InstallFromGitHub: %v", err)
	}
	listed := svc.ListSkills()
	if len(listed) != 1 || listed[0].Name != "gh-skill" || listed[0].InstallType != "clone" {
		t.Fatalf("unexpected skills after install: %+v", listed)
	}
	// Second install with the same name must update in place, not duplicate.
	if err := svc.InstallFromGitHub("https://github.com/owner/other", "gh-skill"); err != nil {
		t.Fatalf("reinstall: %v", err)
	}
	listed = svc.ListSkills()
	if len(listed) != 1 || listed[0].SourceURL != "https://github.com/owner/other" {
		t.Fatalf("expected in-place update, got %+v", listed)
	}
}

func TestInstallFromGitHubCloneFailure(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	bin := t.TempDir()
	writeExecutable(t, bin, "git", "#!/bin/sh\nexit 1\n")
	prependPath(t, bin)

	svc := NewService()
	if err := svc.InstallFromGitHub("https://github.com/owner/repo", "gh-fail"); err == nil {
		t.Fatal("expected clone failure to propagate")
	}
	if len(svc.ListSkills()) != 0 {
		t.Fatal("no skill should be recorded on clone failure")
	}
}

// TestInstallFromGitHubMkdirFailure covers the skills-dir creation failure path
// by placing a regular file where the .claude directory should be.
func TestInstallFromGitHubMkdirFailure(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	if err := os.WriteFile(filepath.Join(home, ".claude"), []byte("x"), 0o600); err != nil {
		t.Fatalf("write blocker: %v", err)
	}
	bin := t.TempDir()
	writeExecutable(t, bin, "git", "#!/bin/sh\nexit 0\n")
	prependPath(t, bin)

	svc := NewService()
	if err := svc.InstallFromGitHub("https://github.com/owner/repo", "gh-skill"); err == nil {
		t.Fatal("expected mkdir failure")
	}
}

func TestInstallFromLocalValidation(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	dir := t.TempDir()

	regularFile := filepath.Join(dir, "file.txt")
	if err := os.WriteFile(regularFile, []byte("x"), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}
	srcDir := t.TempDir()

	svc := NewService()
	cases := []struct {
		name string
		src  string
		dest string
	}{
		{"relative", "relative/path", "loc"},
		{"missing", filepath.Join(dir, "missing"), "loc"},
		{"not-dir", regularFile, "loc"},
		{"bad-name", srcDir, "../escape"},
	}
	for _, c := range cases {
		if err := svc.InstallFromLocal(c.src, c.dest); err == nil {
			t.Errorf("case %q: expected error", c.name)
		}
	}
}

// TestInstallFromLocalSymlinkAndUpdate covers the successful ln path plus the
// in-place update branch, using the real ln binary.
func TestInstallFromLocalSymlinkAndUpdate(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	src := t.TempDir()

	svc := NewService()
	if err := svc.InstallFromLocal(src, "loc-skill"); err != nil {
		t.Fatalf("InstallFromLocal: %v", err)
	}
	listed := svc.ListSkills()
	if len(listed) != 1 || listed[0].InstallType != "symlink" || listed[0].Source != "local" {
		t.Fatalf("unexpected skills: %+v", listed)
	}
	// Update in place.
	if err := svc.InstallFromLocal(src, "loc-skill"); err != nil {
		t.Fatalf("reinstall: %v", err)
	}
	if got := len(svc.ListSkills()); got != 1 {
		t.Fatalf("expected 1 skill after update, got %d", got)
	}
}

// TestInstallFromLocalCopyFallback covers the cp fallback when ln fails.
func TestInstallFromLocalCopyFallback(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	bin := t.TempDir()
	writeExecutable(t, bin, "ln", "#!/bin/sh\nexit 1\n")
	writeExecutable(t, bin, "cp", "#!/bin/sh\nfor last; do :; done\nmkdir -p \"$last\"\n")
	prependPath(t, bin)
	src := t.TempDir()

	svc := NewService()
	if err := svc.InstallFromLocal(src, "copy-skill"); err != nil {
		t.Fatalf("expected cp fallback to succeed, got %v", err)
	}
	if len(svc.ListSkills()) != 1 {
		t.Fatal("expected skill recorded after cp fallback")
	}
}

// TestInstallFromLocalCopyFailure covers both ln and cp failing.
func TestInstallFromLocalCopyFailure(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	bin := t.TempDir()
	writeExecutable(t, bin, "ln", "#!/bin/sh\nexit 1\n")
	writeExecutable(t, bin, "cp", "#!/bin/sh\nexit 1\n")
	prependPath(t, bin)
	src := t.TempDir()

	svc := NewService()
	if err := svc.InstallFromLocal(src, "copy-fail"); err == nil {
		t.Fatal("expected error when both ln and cp fail")
	}
	if len(svc.ListSkills()) != 0 {
		t.Fatal("no skill should be recorded when install fails")
	}
}

// TestInstallFromLocalMkdirFailure covers skills-dir creation failure.
func TestInstallFromLocalMkdirFailure(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	if err := os.WriteFile(filepath.Join(home, ".claude"), []byte("x"), 0o600); err != nil {
		t.Fatalf("write blocker: %v", err)
	}
	svc := NewService()
	if err := svc.InstallFromLocal(t.TempDir(), "loc-skill"); err == nil {
		t.Fatal("expected mkdir failure")
	}
}

func TestUninstallSkillRemovalBranches(t *testing.T) {
	dir := t.TempDir()

	// Symlink-type entry: uses os.Remove (non-recursive).
	linkPath := filepath.Join(dir, "link-skill")
	if err := os.Symlink(dir, linkPath); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	// Clone-type entry: uses os.RemoveAll.
	clonePath := filepath.Join(dir, "clone-skill")
	if err := os.MkdirAll(clonePath, 0o755); err != nil {
		t.Fatalf("mkdir clone: %v", err)
	}
	// Entry with an empty install path: removal skipped.
	s := &Service{
		skills: []Skill{
			{Name: "link", InstallPath: linkPath, InstallType: "symlink"},
			{Name: "clone", InstallPath: clonePath, InstallType: "clone"},
			{Name: "empty", InstallPath: "", InstallType: "existing"},
		},
		path: filepath.Join(t.TempDir(), "skills.json"),
	}
	for _, name := range []string{"link", "clone", "empty", "missing"} {
		if err := s.UninstallSkill(name); err != nil {
			t.Fatalf("UninstallSkill(%s): %v", name, err)
		}
	}
	if _, err := os.Lstat(linkPath); !os.IsNotExist(err) {
		t.Fatalf("symlink should be removed, err=%v", err)
	}
	if _, err := os.Stat(clonePath); !os.IsNotExist(err) {
		t.Fatalf("clone dir should be removed, err=%v", err)
	}
	if len(s.ListSkills()) != 0 {
		t.Fatalf("expected all skills removed, got %+v", s.ListSkills())
	}
}

func TestScanSkillsDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	skillsDir := filepath.Join(home, ".claude", "skills")
	if err := os.MkdirAll(filepath.Join(skillsDir, "skill-a"), 0o755); err != nil {
		t.Fatalf("mkdir skill-a: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(skillsDir, "skill-b"), 0o755); err != nil {
		t.Fatalf("mkdir skill-b: %v", err)
	}
	// A regular file must be skipped.
	if err := os.WriteFile(filepath.Join(skillsDir, "note.txt"), []byte("x"), 0o600); err != nil {
		t.Fatalf("write note: %v", err)
	}

	svc := NewService()
	found, err := svc.ScanSkillsDir()
	if err != nil {
		t.Fatalf("ScanSkillsDir: %v", err)
	}
	if len(found) != 2 {
		t.Fatalf("expected 2 skill dirs, got %+v", found)
	}
	for _, sk := range found {
		if sk.InstallType != "existing" || !sk.Enabled {
			t.Errorf("unexpected scan result entry: %+v", sk)
		}
	}
}

func TestScanSkillsDirMissing(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	svc := NewService()
	if _, err := svc.ScanSkillsDir(); err == nil {
		t.Fatal("expected error when skills dir is missing")
	}
}
