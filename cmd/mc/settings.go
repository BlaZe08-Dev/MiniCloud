package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
)

// settings is $XDG_CONFIG_HOME/minicloud/config.json (by default under ~/.config), written by `mc setup`.
// It names files and never holds a token. Options win over environment variables, and those over this file.
type settings struct {
	CoordinatorURL string `json:"coordinator_url"`
	CAFile         string `json:"ca_file,omitempty"`
	TokenFile      string `json:"token_file,omitempty"`
}

// saved is what loadSettings read; empty without a settings file.
var saved settings

func settingsPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "minicloud", "config.json"), nil
}

// readSettings applies the key file rule (owned by this user, 0600): whoever can write this file chooses
// which coordinator gets the token. No file is no settings, but a link to a missing file is an
// error: the saved coordinator must not silently become the default one.
func readSettings() (settings, error) {
	var s settings
	path, err := settingsPath()
	if err != nil {
		return s, nil // no home directory: nothing can be saved there
	}
	b, err := pki.ReadKeyFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		if fi, lerr := os.Lstat(path); lerr != nil || fi.Mode()&fs.ModeSymlink == 0 {
			return s, nil
		}
		err = errors.New("it is a link to a missing file")
	}
	if err == nil {
		err = json.Unmarshal(b, &s)
	}
	if err != nil {
		return settings{}, fmt.Errorf("settings file %s: %w (fix it, or run mc setup again)", path, err)
	}
	return s, nil
}

// loadSettings fills saved. With MINICLOUD_COORDINATOR_URL set a bad file is ignored, so a setup made of
// environment variables never depends on it.
func loadSettings() (err error) {
	saved, err = readSettings()
	if os.Getenv("MINICLOUD_COORDINATOR_URL") != "" {
		return nil
	}
	return err
}

// credentialFiles returns the CA file for coordURL and the token file of the settings. The settings'
// files belong to the settings' coordinator: they are never used for another address.
func credentialFiles(coordURL string) (caFile, tokenFile string) {
	caFile = os.Getenv("MINICLOUD_CA_FILE")
	if saved.CoordinatorURL == "" || coordURL != saved.CoordinatorURL {
		return caFile, ""
	}
	if caFile == "" {
		caFile = saved.CAFile
	}
	return caFile, saved.TokenFile
}

func cmdSetup(args []string) error {
	const usage = "mc setup [--address <url>] [--ca-file <path>] [--token-file <path>]"
	old, err := readSettings()
	if err != nil {
		fmt.Fprintf(stderr, "ignoring the old settings: %v\n", err)
	}
	fl := flag.NewFlagSet("setup", flag.ContinueOnError)
	addr := fl.String("address", "", "")
	ca := fl.String("ca-file", "", "")
	tok := fl.String("token-file", "", "")
	if words, after, err := parse(fl, args); err != nil || len(words)+len(after) > 0 {
		return usageErr(err, usage)
	}
	if *addr == "" {
		if !isTerminal() {
			return fmt.Errorf("mc setup asks questions and there is no terminal; give the answers as options\nUsage: %s", usage)
		}
		in := bufio.NewReader(stdin)
		ask := func(question, current string) (string, error) {
			fmt.Fprintf(stderr, "%s [%s]: ", question, sanitize(current))
			line, err := in.ReadString('\n')
			if err != nil {
				return "", errors.New("no answer; nothing was saved")
			}
			if line = strings.TrimSpace(line); line == "" {
				return current, nil
			}
			return line, nil
		}
		if old.CoordinatorURL == "" {
			old.CoordinatorURL = "http://127.0.0.1:8080"
		}
		if *addr, err = ask("Coordinator address", old.CoordinatorURL); err != nil {
			return err
		}
		if pki.AllHTTPS(*addr) {
			if *ca == "" {
				if *ca, err = ask("CA file (path)", old.CAFile); err != nil {
					return err
				}
			}
			if *tok == "" {
				if *tok, err = ask("Token file (path, not the token)", old.TokenFile); err != nil {
					return err
				}
			}
		}
	}
	s := settings{CoordinatorURL: strings.TrimSpace(*addr), CAFile: *ca, TokenFile: *tok}
	if err := s.check(); err != nil {
		return fmt.Errorf("%w; nothing was saved", err)
	}
	path, err := s.save()
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Saved to %s\nTry it: mc status\n", path)
	for _, name := range []string{"MINICLOUD_COORDINATOR_URL", "MINICLOUD_CA_FILE", "MINICLOUD_TOKEN_FILE", "MINICLOUD_TOKEN"} {
		if os.Getenv(name) != "" {
			fmt.Fprintf(stderr, "note: %s is set in this terminal and wins over the saved settings\n", name)
		}
	}
	return nil
}

// check makes the paths absolute and refuses settings that cannot work, before anything is written. No
// error repeats a token typed in place of its file.
func (s *settings) check() error {
	urls, err := pki.ParseCoordinatorURLs(s.CoordinatorURL)
	if err != nil {
		return err
	}
	u, err := url.Parse(urls[0])
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return errors.New("the address must look like https://host:8443, without a user name or password")
	}
	for _, p := range []*string{&s.CAFile, &s.TokenFile} {
		if strings.HasPrefix(*p, "mct_") {
			return errors.New("that is a token, not the path of a file; store the token in a file with mode 0600 and give its path")
		}
		if *p != "" {
			if *p, err = filepath.Abs(*p); err != nil {
				return err
			}
		}
	}
	if _, err := pki.ClientTransport(s.CoordinatorURL, s.CAFile); err != nil {
		return err
	}
	if s.TokenFile == "" {
		return nil
	}
	if u.Scheme != "https" {
		return errors.New("a token is only sent over https; leave the token file out or use an https address")
	}
	b, err := pki.ReadKeyFile(s.TokenFile)
	if err != nil {
		return err
	}
	if t := strings.TrimSpace(string(b)); !strings.HasPrefix(t, "mct_") || len(t) != 47 {
		return fmt.Errorf("%s does not hold a MiniCloud token (mct_ and 43 more characters)", s.TokenFile)
	}
	return nil
}

func (s settings) save() (string, error) {
	path, err := settingsPath()
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, "config-*.tmp") // mode 0600; renamed over the old file when complete
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	b, _ := json.MarshalIndent(s, "", "  ")
	_, err = tmp.Write(append(b, '\n'))
	if err = errors.Join(err, tmp.Close()); err != nil {
		return "", err
	}
	return path, os.Rename(tmp.Name(), path)
}
