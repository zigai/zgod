package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSplitCommandTokens(t *testing.T) {
	tokens, err := splitCommandTokens(`cp "file with spaces.txt" ./dest`)
	if err != nil {
		t.Fatalf("splitCommandTokens() error: %v", err)
	}

	if len(tokens) != 3 {
		t.Fatalf("splitCommandTokens() returned %d tokens, want 3", len(tokens))
	}

	if tokens[1] != "file with spaces.txt" {
		t.Fatalf("token[1] = %q, want %q", tokens[1], "file with spaces.txt")
	}
}

func TestSplitCommandTokensRejectsUnterminatedQuote(t *testing.T) {
	_, err := splitCommandTokens(`cp "unterminated`)
	if err == nil {
		t.Fatal("splitCommandTokens() should fail for unterminated quote")
	}
}

func TestCommandReferencesExistingPathsFallbackOnUnterminatedQuote(t *testing.T) {
	tempDir := t.TempDir()

	ok, err := commandReferencesExistingPaths(`cat ./missing "unterminated`, tempDir)
	if err != nil {
		t.Fatalf("commandReferencesExistingPaths() error: %v", err)
	}

	if ok {
		t.Fatal(
			"commandReferencesExistingPaths() = true, want false for missing path in malformed quoting",
		)
	}
}

func TestCommandReferencesExistingPathsFallbackKeepsUnterminatedQuotedPath(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(dir, "file with spaces.txt"),
		[]byte("data"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}

	for _, command := range []string{`cat "file with spaces.txt`, `cat 'file with spaces.txt`} {
		ok, err := commandReferencesExistingPaths(command, dir)
		if err != nil || !ok {
			t.Fatalf(
				"commandReferencesExistingPaths(%q) = %v, %v; want true, nil",
				command,
				ok,
				err,
			)
		}
	}
}

func TestSplitCommandTokensPreservesWindowsBackslashes(t *testing.T) {
	tokens, err := splitCommandTokens(`type C:\Users\me\file.txt`)
	if err != nil {
		t.Fatalf("splitCommandTokens() error: %v", err)
	}

	if len(tokens) != 2 {
		t.Fatalf("splitCommandTokens() returned %d tokens, want 2", len(tokens))
	}

	if tokens[1] != `C:\Users\me\file.txt` {
		t.Fatalf("token[1] = %q, want %q", tokens[1], `C:\Users\me\file.txt`)
	}
}

func TestPrimaryCommandSkipsWrapperOptions(t *testing.T) {
	tests := []struct {
		name      string
		tokens    []string
		wantName  string
		wantIndex int
	}{
		{
			name:      "env options and assignments",
			tokens:    []string{"env", "-i", "FOO=bar", "cat", "file.txt"},
			wantName:  "cat",
			wantIndex: 3,
		},
		{
			name:      "sudo flag",
			tokens:    []string{"sudo", "-E", "cat", "file.txt"},
			wantName:  "cat",
			wantIndex: 2,
		},
		{
			name:      "sudo option with argument",
			tokens:    []string{"sudo", "-u", "postgres", "psql"},
			wantName:  "psql",
			wantIndex: 3,
		},
		{
			name:      "time flag",
			tokens:    []string{"time", "-p", "cat", "file.txt"},
			wantName:  "cat",
			wantIndex: 2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotName, gotIndex := primaryCommand(tt.tokens)
			if gotName != tt.wantName || gotIndex != tt.wantIndex {
				t.Fatalf(
					"primaryCommand(%v) = (%q, %d), want (%q, %d)",
					tt.tokens,
					gotName,
					gotIndex,
					tt.wantName,
					tt.wantIndex,
				)
			}
		})
	}
}

func TestCommandReferencesExistingPathsNoPathTokens(t *testing.T) {
	ok, err := commandReferencesExistingPaths("echo hello", t.TempDir())
	if err != nil {
		t.Fatalf("commandReferencesExistingPaths() error: %v", err)
	}

	if !ok {
		t.Fatal("expected command with no path tokens to pass")
	}
}

func TestCommandReferencesExistingPathsRelativePath(t *testing.T) {
	baseDir := t.TempDir()
	fileName := "existing.txt"

	filePath := filepath.Join(baseDir, fileName)
	if err := os.WriteFile(filePath, []byte("ok"), 0o600); err != nil {
		t.Fatalf("WriteFile() error: %v", err)
	}

	ok, err := commandReferencesExistingPaths("./"+fileName, baseDir)
	if err != nil {
		t.Fatalf("commandReferencesExistingPaths() error: %v", err)
	}

	if !ok {
		t.Fatal("expected existing relative path to pass")
	}
}

func TestCommandReferencesExistingPathsFlagValue(t *testing.T) {
	baseDir := t.TempDir()

	filePath := filepath.Join(baseDir, "input.txt")
	if err := os.WriteFile(filePath, []byte("ok"), 0o600); err != nil {
		t.Fatalf("WriteFile() error: %v", err)
	}

	command := "--input=" + filepath.ToSlash(filePath)

	ok, err := commandReferencesExistingPaths(command, baseDir)
	if err != nil {
		t.Fatalf("commandReferencesExistingPaths() error: %v", err)
	}

	if !ok {
		t.Fatal("expected flag path value to pass when file exists")
	}
}

func TestCommandReferencesExistingPathsMissingPath(t *testing.T) {
	baseDir := t.TempDir()

	ok, err := commandReferencesExistingPaths("./missing.txt", baseDir)
	if err != nil {
		t.Fatalf("commandReferencesExistingPaths() error: %v", err)
	}

	if ok {
		t.Fatal("expected missing path to fail")
	}
}

func TestCommandReferencesExistingPathsMissingWindowsPath(t *testing.T) {
	ok, err := commandReferencesExistingPaths(`type C:\Users\me\missing.txt`, t.TempDir())
	if err != nil {
		t.Fatalf("commandReferencesExistingPaths() error: %v", err)
	}

	if ok {
		t.Fatal("expected missing Windows path to fail")
	}
}

func TestCommandReferencesExistingPathsIgnoresURLs(t *testing.T) {
	ok, err := commandReferencesExistingPaths("curl https://example.com/file.txt", t.TempDir())
	if err != nil {
		t.Fatalf("commandReferencesExistingPaths() error: %v", err)
	}

	if !ok {
		t.Fatal("expected URL-only command to pass")
	}
}

func TestCommandReferencesExistingPathsIgnoresGitCheckoutRef(t *testing.T) {
	ok, err := commandReferencesExistingPaths("git checkout feature/foo", t.TempDir())
	if err != nil {
		t.Fatalf("commandReferencesExistingPaths() error: %v", err)
	}

	if !ok {
		t.Fatal("expected git ref to not be treated as a missing path")
	}
}

func TestShouldSkipGitRefTokenKeepsExplicitWindowsPaths(t *testing.T) {
	tests := []string{`.\file.txt`, `..\file.txt`, `~\file.txt`, `C:\Users\me\file.txt`}
	for _, token := range tests {
		if shouldSkipGitRefToken("git", "checkout", token, false) {
			t.Fatalf("shouldSkipGitRefToken(%q) = true, want false", token)
		}
	}
}

func TestCommandReferencesExistingPathsSedCommandUsesFileArgument(t *testing.T) {
	baseDir := t.TempDir()

	filePath := filepath.Join(baseDir, "input.txt")
	if err := os.WriteFile(filePath, []byte("a\n"), 0o600); err != nil {
		t.Fatalf("WriteFile() error: %v", err)
	}

	ok, err := commandReferencesExistingPaths(`sed 's/a/b/' input.txt`, baseDir)
	if err != nil {
		t.Fatalf("commandReferencesExistingPaths() error: %v", err)
	}

	if !ok {
		t.Fatal("expected sed script token to be ignored and input file to be checked")
	}
}

func TestCommandReferencesExistingPathsBareChangeDirectoryTarget(t *testing.T) {
	baseDir := t.TempDir()
	if err := os.Mkdir(filepath.Join(baseDir, "src"), 0o755); err != nil {
		t.Fatalf("Mkdir() error: %v", err)
	}

	ok, err := commandReferencesExistingPaths("cd src", baseDir)
	if err != nil {
		t.Fatalf("commandReferencesExistingPaths() error: %v", err)
	}

	if !ok {
		t.Fatal("expected bare cd target to be treated as a path")
	}
}

func TestCommandReferencesExistingPathsAllowsCreatorCommandTargets(t *testing.T) {
	baseDir := t.TempDir()

	nestedDir := filepath.Join(baseDir, "nested")
	if err := os.Mkdir(nestedDir, 0o755); err != nil {
		t.Fatalf("Mkdir() error: %v", err)
	}

	existingPath := filepath.Join(baseDir, "existing.txt")
	if err := os.WriteFile(existingPath, []byte("ok"), 0o600); err != nil {
		t.Fatalf("WriteFile() error: %v", err)
	}

	tests := []string{
		"touch new.txt",
		"touch nested/file.txt",
		"mkdir out",
		"mkdir nested/dir",
		"cp existing.txt nested/new.txt",
		"mv existing.txt nested/new.txt",
		"echo README.md",
	}

	for _, command := range tests {
		ok, err := commandReferencesExistingPaths(command, baseDir)
		if err != nil {
			t.Fatalf("commandReferencesExistingPaths(%q) error: %v", command, err)
		}

		if !ok {
			t.Fatalf("expected %q to pass without requiring existing bare arguments", command)
		}
	}
}

func TestCommandReferencesExistingPathsCatBareFileArgument(t *testing.T) {
	baseDir := t.TempDir()

	filePath := filepath.Join(baseDir, "existing.txt")
	if err := os.WriteFile(filePath, []byte("ok"), 0o600); err != nil {
		t.Fatalf("WriteFile() error: %v", err)
	}

	ok, err := commandReferencesExistingPaths("cat existing.txt", baseDir)
	if err != nil {
		t.Fatalf("commandReferencesExistingPaths() error: %v", err)
	}

	if !ok {
		t.Fatal("expected cat with existing bare file argument to pass")
	}

	ok, err = commandReferencesExistingPaths("cat missing.txt", baseDir)
	if err != nil {
		t.Fatalf("commandReferencesExistingPaths() error: %v", err)
	}

	if ok {
		t.Fatal("expected cat with missing bare file argument to fail")
	}
}

func TestCommandReferencesExistingPathsPathLikeEchoArgumentStillRequiresExistingPath(t *testing.T) {
	baseDir := t.TempDir()

	ok, err := commandReferencesExistingPaths("echo nested/file.txt", baseDir)
	if err != nil {
		t.Fatalf("commandReferencesExistingPaths() error: %v", err)
	}

	if ok {
		t.Fatal("expected path-like bare argument to require an existing path")
	}
}

func TestCommandReferencesExistingPathsMakeDirectoryFlag(t *testing.T) {
	baseDir := t.TempDir()
	if err := os.Mkdir(filepath.Join(baseDir, "build"), 0o755); err != nil {
		t.Fatalf("Mkdir() error: %v", err)
	}

	ok, err := commandReferencesExistingPaths("make -C build", baseDir)
	if err != nil {
		t.Fatalf("commandReferencesExistingPaths() error: %v", err)
	}

	if !ok {
		t.Fatal("expected make -C target to be treated as a path")
	}
}

func TestCommandReferencesExistingPathsOutputRedirectionParentExists(t *testing.T) {
	ok, err := commandReferencesExistingPaths("> out.txt", t.TempDir())
	if err != nil {
		t.Fatalf("commandReferencesExistingPaths() error: %v", err)
	}

	if !ok {
		t.Fatal("expected output redirection to allow creating a new file")
	}
}

func TestCommandReferencesExistingPathsEditorAllowsCreateableFile(t *testing.T) {
	ok, err := commandReferencesExistingPaths("vim foo.txt", t.TempDir())
	if err != nil {
		t.Fatalf("commandReferencesExistingPaths() error: %v", err)
	}

	if !ok {
		t.Fatal("expected editor command to allow creating a new file")
	}
}

func TestCommandReferencesExistingPathsGlob(t *testing.T) {
	baseDir := t.TempDir()

	filePath := filepath.Join(baseDir, "sample.log")
	if err := os.WriteFile(filePath, []byte("ok"), 0o600); err != nil {
		t.Fatalf("WriteFile() error: %v", err)
	}

	pattern := filepath.Join(baseDir, "*.log")
	pattern = strings.ReplaceAll(pattern, "\\", "/")

	ok, err := commandReferencesExistingPaths(pattern, baseDir)
	if err != nil {
		t.Fatalf("commandReferencesExistingPaths() error: %v", err)
	}

	if !ok {
		t.Fatal("expected glob to pass when at least one match exists")
	}
}

func TestCommandReferencesExistingPathsCompactsEmptyTokens(t *testing.T) {
	tempDir := t.TempDir()

	filePath := filepath.Join(tempDir, "file.txt")
	if err := os.WriteFile(filePath, []byte("ok"), 0o600); err != nil {
		t.Fatalf("WriteFile error: %v", err)
	}

	// cat "" ./file.txt -> "" is compacted, cat ./file.txt references existing file
	ok, err := commandReferencesExistingPaths(`cat "" ./file.txt`, tempDir)
	if err != nil {
		t.Fatalf("commandReferencesExistingPaths error: %v", err)
	}

	if !ok {
		t.Fatal("commandReferencesExistingPaths() = false, want true when empty token is compacted")
	}

	// cat "" ./missing.txt -> "" is compacted, cat ./missing.txt rejects missing file
	ok, err = commandReferencesExistingPaths(`cat "" ./missing.txt`, tempDir)
	if err != nil {
		t.Fatalf("commandReferencesExistingPaths error: %v", err)
	}

	if ok {
		t.Fatal("commandReferencesExistingPaths() = true, want false for missing file")
	}
}

func newPathFixtureDirectory(t *testing.T) string {
	t.Helper()

	baseDir := t.TempDir()
	if err := os.Mkdir(filepath.Join(baseDir, "src"), 0o750); err != nil {
		t.Fatalf("Mkdir() error: %v", err)
	}

	for _, name := range []string{"existing.txt", filepath.Join("src", "inner.txt")} {
		if err := os.WriteFile(filepath.Join(baseDir, name), []byte("ok"), 0o600); err != nil {
			t.Fatalf("WriteFile(%q) error: %v", name, err)
		}
	}

	return baseDir
}

func assertCommandPathResults(t *testing.T, baseDir string, commands map[string]bool) {
	t.Helper()

	for command, want := range commands {
		got, err := commandReferencesExistingPaths(command, baseDir)
		if err != nil {
			t.Errorf("commandReferencesExistingPaths(%q) error: %v", command, err)

			continue
		}

		if got != want {
			t.Errorf("commandReferencesExistingPaths(%q) = %v, want %v", command, got, want)
		}
	}
}

func TestCommandReferencesExistingPathsSplitsShellCommands(t *testing.T) {
	baseDir := newPathFixtureDirectory(t)
	quotedBase := "'" + filepath.ToSlash(baseDir) + "'"

	assertCommandPathResults(t, baseDir, map[string]bool{
		"cat existing.txt | grep foo":                           true,
		"cd " + quotedBase + "; echo hi":                        true,
		"cp existing.txt dst.txt && echo ok":                    true,
		"sed 's/a/b/' existing.txt | wc -l":                     true,
		"cat existing.txt; cat existing.txt":                    true,
		"cat existing.txt|grep foo||echo none&":                 true,
		"cat missing.txt | grep foo":                            false,
		"echo ok && cat missing.txt":                            false,
		"cat existing.txt\ncat missing.txt":                     false,
		"cd src && cat inner.txt":                               true,
		"cat inner.txt":                                         false,
		"(cd src && cat inner.txt) && cat existing.txt":         true,
		"(cd src); cat inner.txt":                               false,
		"cd src | cat inner.txt":                                false,
		"mkdir -p a/b && cd a/b":                                true,
		"mkdir build && cd build && touch out.txt":              true,
		"git clone https://example.com/org/repo.git && cd repo": true,
		"cat <<EOF > out.txt\nsee ./missing/path\nEOF":          true,
		"cat <<-EOF\n\t./missing/path\n\tEOF\ncat missing.txt":  false,
		"echo hi # ./missing/path":                              true,
		"cat $(printf ./missing.txt)":                           true,
		"cat \"$(printf ./missing.txt)\" missing.txt":           false,
		"cat `printf ./missing.txt`":                            true,
		"diff <(sort existing.txt) <(sort ./missing.txt)":       true,
		"cat existing.{txt,bak}":                                true,
		"cat './missing.txt|grep foo'":                          false,
		"sudo cat existing.txt":                                 true,
		"[ -f ./missing.txt ] || touch missing.txt":             true,
	})
}

func TestCommandReferencesExistingPathsRedirections(t *testing.T) {
	baseDir := newPathFixtureDirectory(t)

	assertCommandPathResults(t, baseDir, map[string]bool{
		"echo hi 2>&1":                     true,
		"cat <&0":                          true,
		"echo hi 1>&2":                     true,
		"echo hi >&2":                      true,
		"echo hi 2>&-":                     true,
		"exec 0<&3 3<&-":                   true,
		"echo hi >& 2":                     true,
		"echo hi &>/dev/null":              true,
		"echo hi>out.txt":                  true,
		"cat<existing.txt":                 true,
		"cat<missing.txt":                  false,
		"cat < missing.txt":                false,
		"echo hi > missing/out.txt":        false,
		"echo hi 2>missing/err.log":        false,
		"echo hi >&missing/out.txt":        false,
		"echo hi <>missing/out.txt":        false,
		"echo hi > out.txt && cat out.txt": true,
		"cat <<< ./missing.txt":            true,
		"echo '>' ./missing.txt":           false,
	})
}

func TestCommandReferencesExistingPathsIgnoresNonPathSlashTokens(t *testing.T) {
	baseDir := newPathFixtureDirectory(t)

	assertCommandPathResults(t, baseDir, map[string]bool{
		"go test ./...":                                         true,
		"go build ./... && go vet pkg/...":                      true,
		"go get github.com/spf13/cobra":                         true,
		"go install golang.org/x/tools/gopls@latest":            true,
		"docker run ghcr.io/org/app":                            true,
		"docker pull library/postgres":                          true,
		"docker build -t user/app .":                            true,
		"docker run -v ./src:/data image/name":                  true,
		"npm install @types/node":                               true,
		"npx @biomejs/biome check":                              true,
		`curl -H "Content-Type: application/json"`:              true,
		"curl --data-binary @payload --header Accept:text/html": true,
		"http POST example.com accept:application/json":         true,
		"echo application/json text/html":                       true,
		"ip addr add 192.168.1.1/24 dev eth0":                   true,
		"nmap 10.0.0.0/24":                                      true,
		"ip -6 route add fe80::/10 dev eth0":                    true,
		"ufw allow 80/tcp && ufw allow 53/udp":                  true,
		"echo 1/2 2024/01/02":                                   true,
		"trivy image org/app:1.2":                               true,
		"grep -E 'foo\\s+bar' existing.txt":                     true,
		`rg '\bword\b'`:                                         true,
		"awk '/pattern/ {print $1}' existing.txt":               true,
		"awk -F/ '{print $2}' existing.txt":                     true,
		`python3 -c 'print("a\nb")'`:                            true,
		"python3 -c 'open(\"missing/file\")' missing/arg":       true,
		"node -e 'require(\"./missing\")'":                      true,
		"bash -c 'cat ./missing.txt'":                           true,
		"jq '.items[] | .a/.b' existing.txt":                    true,
		"grep -e foo/bar -e baz/qux existing.txt":               true,
		"grep -rn foo/bar src":                                  true,
		"sed -e 's|a|b|' -e '/x/d' existing.txt":                true,
		"perl -pe 's#a/b#c#' existing.txt":                      true,
		"find . -path './missing/*' -prune -o -name '*.go'":     true,
		"git push origin feat/login":                            true,
		"git pull origin feat/login":                            true,
		"git merge origin/main":                                 true,
		"git rebase origin/main":                                true,
		"git reset --hard origin/main":                          true,
		"git diff origin/main..HEAD":                            true,
		"git log origin/main":                                   true,
		"git branch -d feat/old":                                true,
		"git fetch origin refs/pull/123/head":                   true,
		"git cherry-pick feat/fix":                              true,
		"git show origin/main:README.md":                        true,
		"git tag v1/2":                                          true,
		"git -c user.name=a checkout feat/x":                    true,
		"git --namespace team/a log feat/x":                     true,
		"git checkout -b feat/x origin/main":                    true,
		"git commit -am wip/fix":                                true,
		`git commit -m "move a/b to c/d"`:                       true,
		"git restore --source=origin/main existing.txt":         true,
		"git worktree add ../wt-name -b feat/wt origin/main":    true,
		"kubectl get deploy/api":                                true,
		"kubectl logs pod/web":                                  true,
		"gh pr view owner/repo":                                 true,
		"export PATH=/missing/bin:/usr/bin":                     true,
		"PYTHONPATH=missing/lib python3 -m pytest":              true,
		"cc -I/missing/include main.c":                          true,
		"grep -C 3 foo existing.txt":                            true,
		"git commit -C HEAD":                                    true,
	})
}

func TestCommandReferencesExistingPathsStillDetectsMissingPaths(t *testing.T) {
	baseDir := newPathFixtureDirectory(t)

	assertCommandPathResults(t, baseDir, map[string]bool{
		"cat missing.txt": false,
		"cd " + filepath.ToSlash(baseDir) + "/nonexistent/dir": false,
		"cd -P missing":                               false,
		"git diff -- ./missing.go":                    false,
		"git diff -- missing/file.go":                 false,
		"git checkout ./missing.go":                   false,
		"git -C missing status":                       false,
		"go run ./cmd/missing":                        false,
		"echo nested/missing.txt":                     false,
		"grep foo ./missing.txt":                      false,
		"grep -f ./missing.txt existing.txt":          false,
		"awk -f missing.awk existing.txt":             false,
		"sed 's/a/b/' missing.txt":                    false,
		"python3 ./missing.py":                        false,
		"bash -c 'echo hi' > missing/out.txt":         false,
		"make -C missing":                             false,
		"tar -xzf existing.txt -C missing":            false,
		"find ./missing -name '*.go'":                 false,
		"docker build -f ./missing/Dockerfile .":      false,
		"mkdir missing/child":                         false,
		"cp missing.txt dst.txt 2>/dev/null":          false,
		"cp existing.txt missing/dst.txt 2>/dev/null": false,
	})
}

func TestCommandReferencesExistingPathsQuoteAwareVariables(t *testing.T) {
	baseDir := newPathFixtureDirectory(t)

	t.Setenv("IMPORT_TEST_DIR", baseDir)
	t.Setenv("IMPORT_TEST_UNSET_DIR", "")

	if err := os.Unsetenv("IMPORT_TEST_UNSET_DIR"); err != nil {
		t.Fatalf("Unsetenv() error: %v", err)
	}

	assertCommandPathResults(t, baseDir, map[string]bool{
		`cat "$IMPORT_TEST_DIR/existing.txt"`:         true,
		"cat $IMPORT_TEST_DIR/existing.txt":           true,
		"cat ${IMPORT_TEST_DIR}/src/inner.txt":        true,
		"cat $IMPORT_TEST_DIR/missing.txt":            false,
		"cat '$IMPORT_TEST_DIR/existing.txt'":         false,
		`cat \$IMPORT_TEST_DIR/existing.txt`:          false,
		"cat $IMPORT_TEST_UNSET_DIR/foo":              true,
		"cat ${IMPORT_TEST_UNSET_DIR}/foo":            true,
		"cd $IMPORT_TEST_UNSET_DIR && cat inner.txt":  true,
		"cd $IMPORT_TEST_UNSET_DIR && cat /missing/x": false,
		"cd $IMPORT_TEST_DIR/src && cat inner.txt":    true,
	})
}

func TestCommandReferencesExistingPathsAfterSubstitutions(t *testing.T) {
	baseDir := newPathFixtureDirectory(t)

	assertCommandPathResults(t, baseDir, map[string]bool{
		`echo $(echo ")") && cat existing.txt`:                                true,
		`echo $(echo ")") && cat /definitely/missing`:                         false,
		`echo $(echo ')') && cat missing.txt`:                                 false,
		`echo $(echo \)) && cat missing.txt`:                                  false,
		`echo $(echo \() && cat missing.txt`:                                  false,
		`echo $(echo \") && cat missing.txt`:                                  false,
		`echo $(echo "a\")b") && cat missing.txt`:                             false,
		`echo $(echo '\') && cat missing.txt`:                                 false,
		`echo $(echo "$(echo ')')") && cat missing.txt`:                       false,
		"echo $(echo `echo ')'`) && cat missing.txt":                          false,
		`echo "$(echo '"')" && cat missing.txt`:                               false,
		"echo \"`echo '\"'`\" && cat missing.txt":                             false,
		"diff <(echo \")\") x && cat missing.txt":                             false,
		"echo $((1+(2))) && cat missing.txt":                                  false,
		"echo $(echo hi # isn't )\n) && cat missing.txt":                      false,
		"echo $(cat <<EOF\nisn't )\nEOF\n) && cat missing.txt":                false,
		"git commit -m \"$(cat <<'EOF'\nisn't )\nEOF\n)\" && cat missing.txt": false,
		`echo $(echo ")`: true,
	})
}

func TestTokenizeShellCommandKeepsSubstitutionInOneToken(t *testing.T) {
	tokens, err := tokenizeShellCommand(`echo $(echo ")" "$(echo ')')") done`)
	if err != nil {
		t.Fatalf("tokenizeShellCommand() error: %v", err)
	}

	got := commandTokenTexts(tokens)
	want := []string{"echo", `$(echo ")" "$(echo ')')")`, "done"}

	if !slices.Equal(got, want) {
		t.Fatalf("tokenizeShellCommand() = %q, want %q", got, want)
	}
}
