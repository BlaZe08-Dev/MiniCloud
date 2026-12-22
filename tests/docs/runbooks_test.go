package docs_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

var (
	minicloudEnvRe = regexp.MustCompile(`\bMINICLOUD_[A-Z0-9_]+\b`)
	mdAnchorLinkRe = regexp.MustCompile(`\[[^\]]+\]\(([^)\s]+#[^)\s]+)\)`)
	mdInlineLinkRe = regexp.MustCompile(`\[([^\]]+)\]\([^)]+\)`)
	atxHeadingRe   = regexp.MustCompile(`^#{1,6}\s+(.+?)(?:\s+#+\s*)?$`)
	lineAnchorRe   = regexp.MustCompile(`^L[0-9]+(?:-L[0-9]+)?$`)
	keyModeRe      = regexp.MustCompile(`(?:^|\s)(?:install\b[^#\n]*?-m\s+|chmod\s+)([0-7]{3,4})\b`)
	keySymChmodRe  = regexp.MustCompile(`(?:^|\s)chmod\s+(?:[ugoa]*[+=][rwxXst]*[go][rwx]*|a\+)`)
	shellCmdSepRe  = regexp.MustCompile(`\s*(?:&&|\|\||;)\s*`)
)

func TestRunbooksAndSystemdEnvVarsExistInCodeOrScripts(t *testing.T) {
	root := findRepoRoot(t)

	known := make(map[string]bool)
	for _, relDir := range []string{"cmd", "internal", "scripts"} {
		base := filepath.Join(root, relDir)
		err := filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			name := d.Name()
			if relDir == "scripts" {
				if !strings.HasSuffix(name, ".sh") {
					return nil
				}
			} else if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				return nil
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for _, m := range minicloudEnvRe.FindAllString(string(b), -1) {
				known[m] = true
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", relDir, err)
		}
	}

	for _, relDir := range []string{"docs/runbooks", "deployments/systemd"} {
		base := filepath.Join(root, relDir)
		entries, err := os.ReadDir(base)
		if err != nil {
			t.Fatalf("readdir %s: %v", relDir, err)
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			path := filepath.Join(base, entry.Name())
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read %s: %v", path, err)
			}
			lines := strings.Split(string(b), "\n")
			for i, line := range lines {
				for _, envName := range minicloudEnvRe.FindAllString(line, -1) {
					if !known[envName] {
						t.Errorf("%s/%s:%d references %s, which does not exist in cmd/, internal/ (non-test), or scripts/*.sh",
							relDir, entry.Name(), i+1, envName)
					}
				}
			}
		}
	}
}

func TestRunbooksAnchorLinksResolve(t *testing.T) {
	root := findRepoRoot(t)
	runbooksDir := filepath.Join(root, "docs", "runbooks")

	entries, err := os.ReadDir(runbooksDir)
	if err != nil {
		t.Fatalf("readdir %s: %v", runbooksDir, err)
	}

	slugCache := make(map[string]map[string]bool)
	getSlugs := func(absPath string) (map[string]bool, error) {
		if s, ok := slugCache[absPath]; ok {
			return s, nil
		}
		b, err := os.ReadFile(absPath)
		if err != nil {
			return nil, err
		}
		s := extractHeadingSlugs(string(b))
		slugCache[absPath] = s
		return s, nil
	}

	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") {
			continue
		}
		srcPath := filepath.Join(runbooksDir, entry.Name())
		b, err := os.ReadFile(srcPath)
		if err != nil {
			t.Fatalf("read %s: %v", srcPath, err)
		}

		inFence := false
		for i, line := range strings.Split(string(b), "\n") {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
				inFence = !inFence
				continue
			}
			if inFence {
				continue
			}
			for _, m := range mdAnchorLinkRe.FindAllStringSubmatch(line, -1) {
				rawTarget := m[1]
				if strings.HasPrefix(rawTarget, "http://") || strings.HasPrefix(rawTarget, "https://") {
					continue
				}
				parts := strings.SplitN(rawTarget, "#", 2)
				targetFile, anchor := parts[0], parts[1]
				if lineAnchorRe.MatchString(anchor) {
					continue
				}
				absTarget := srcPath
				if targetFile != "" {
					absTarget = filepath.Clean(filepath.Join(filepath.Dir(srcPath), targetFile))
				}
				slugs, err := getSlugs(absTarget)
				if err != nil {
					t.Errorf("docs/runbooks/%s:%d link %q: cannot read %s: %v",
						entry.Name(), i+1, rawTarget, targetFile, err)
					continue
				}
				if !slugs[anchor] {
					t.Errorf("docs/runbooks/%s:%d anchor #%s not found in %s",
						entry.Name(), i+1, anchor, absTarget)
				}
			}
		}
	}
}

// extractHeadingSlugs computes GitHub-compatible heading anchor slugs for a markdown file.
func extractHeadingSlugs(content string) map[string]bool {
	slugs := make(map[string]bool)
	counts := make(map[string]int)
	inFence := false

	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		m := atxHeadingRe.FindStringSubmatch(trimmed)
		if m == nil {
			continue
		}
		base := githubSlug(m[1])
		if base == "" {
			continue
		}
		if n := counts[base]; n > 0 {
			slug := base + "-" + strconv.Itoa(n)
			slugs[slug] = true
		} else {
			slugs[base] = true
		}
		counts[base]++
	}
	return slugs
}

func githubSlug(heading string) string {
	heading = mdInlineLinkRe.ReplaceAllString(heading, "$1")
	var b strings.Builder
	for _, r := range strings.ToLower(heading) {
		switch {
		case unicode.IsLetter(r) || unicode.IsNumber(r) || r == '_' || r == '-':
			b.WriteRune(r)
		case r == ' ':
			b.WriteByte('-')
		}
	}
	return b.String()
}

// TestRunbooksKeyFilesHaveNoGroupOrOtherBits guards that no runbook installs or chmods a *.key
// file with group or other permission bits (pki.ReadKeyFile rejects mode & 0077 != 0).
func TestRunbooksKeyFilesHaveNoGroupOrOtherBits(t *testing.T) {
	root := findRepoRoot(t)
	runbooksDir := filepath.Join(root, "docs", "runbooks")

	entries, err := os.ReadDir(runbooksDir)
	if err != nil {
		t.Fatalf("readdir %s: %v", runbooksDir, err)
	}

	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") {
			continue
		}
		path := filepath.Join(runbooksDir, entry.Name())
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		lines := strings.Split(string(b), "\n")
		for i := 0; i < len(lines); i++ {
			startLine := i + 1
			joined := lines[i]
			for strings.HasSuffix(strings.TrimRight(joined, " \t"), "\\") && i+1 < len(lines) {
				joined = strings.TrimSuffix(strings.TrimRight(joined, " \t"), "\\") + " " + strings.TrimSpace(lines[i+1])
				i++
			}
			if !strings.Contains(joined, ".key") {
				continue
			}
			for _, cmd := range shellCmdSepRe.Split(joined, -1) {
				if !strings.Contains(cmd, ".key") {
					continue
				}
				for _, m := range keyModeRe.FindAllStringSubmatch(cmd, -1) {
					mode, err := strconv.ParseUint(m[1], 8, 32)
					if err != nil {
						t.Fatalf("docs/runbooks/%s:%d parse mode %q: %v", entry.Name(), startLine, m[1], err)
					}
					if mode&0o077 != 0 {
						t.Errorf("docs/runbooks/%s:%d sets mode %s on a *.key file; group/other bits must be 0 (use 0400 or 0600)",
							entry.Name(), startLine, m[1])
					}
				}
				if keySymChmodRe.MatchString(cmd) {
					t.Errorf("docs/runbooks/%s:%d grants group/other bits via symbolic chmod on a *.key file",
						entry.Name(), startLine)
				}
			}
		}
	}
}
