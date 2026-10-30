package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gofast/akamai/config"
)

// The layout `gofast serve` works in (plan "akm.kubap.pl", step A3). Every file the engine reads or writes — the
// node tools in jsrun/, the stores (sbsd_builds.json, sensor/*.json, sbsdstatic/), debug dumps, failures/ — is a
// path relative to one folder, the HOME. serve changes into it at start, so the exe runs the same from any
// working folder (pm2, a shortcut, another shell) and nothing has to be started "from the right place".
//
// The hosted layout:
//
//	akm\
//	  gofast.exe
//	  .env            secrets and knobs (never packed, never committed)
//	  data\           HOME: jsrun\ sensor\ sbsdstatic\ sbsd_builds.json … failures\
//
// The development layout is the repo folder itself: myflow/gofast holds gofast.exe, jsrun/ and the stores side by
// side, so HOME is that folder and a .env there is picked up too.

// serveEnvFile is the .env serve loads: AKM_ENV_FILE, else the one beside the exe, else one in the working folder.
// "" when there is none.
func serveEnvFile() string {
	if v := config.Get("AKM_ENV_FILE"); v != "" {
		return v
	}
	var tries []string
	if d := exeDir(); d != "" {
		tries = append(tries, filepath.Join(d, ".env"))
	}
	tries = append(tries, ".env")
	for _, p := range tries {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p
		}
	}
	return ""
}

// exeDir is the folder of the running exe; "" under `go run` / `go test`, whose exe is a temp build.
func exeDir() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if s := filepath.ToSlash(exe); strings.Contains(s, "/go-build") || strings.HasSuffix(s, ".test.exe") || strings.HasSuffix(s, ".test") {
		return ""
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	return filepath.Dir(exe)
}

// serveHome resolves HOME: GOFAST_HOME (a relative value is taken from the .env's folder, or the exe's), else
// <exe dir>/data when it exists, else the exe's folder when it holds jsrun/ (the repo layout), else the working
// folder (go run).
func serveHome(envFile string) (string, error) {
	base := exeDir()
	if envFile != "" {
		base = filepath.Dir(envFile)
	}
	if v := config.Get("GOFAST_HOME"); v != "" {
		if !filepath.IsAbs(v) && base != "" {
			v = filepath.Join(base, v)
		}
		fi, err := os.Stat(v)
		if err != nil || !fi.IsDir() {
			return "", fmt.Errorf("GOFAST_HOME=%s is not a folder", v)
		}
		return filepath.Abs(v)
	}
	if d := exeDir(); d != "" {
		if fi, err := os.Stat(filepath.Join(d, "data")); err == nil && fi.IsDir() {
			return filepath.Join(d, "data"), nil
		}
		if fi, err := os.Stat(filepath.Join(d, "jsrun")); err == nil && fi.IsDir() {
			return d, nil
		}
	}
	return os.Getwd()
}

// enterServeHome loads the .env, resolves HOME and changes into it. It returns what it used, for the startup log.
func enterServeHome() (home, envFile string, err error) {
	envFile = serveEnvFile()
	if envFile != "" {
		if envFile, err = filepath.Abs(envFile); err != nil {
			return "", "", err
		}
		if err := config.LoadDotEnv(envFile); err != nil {
			return "", "", err
		}
	}
	if home, err = serveHome(envFile); err != nil {
		return "", "", err
	}
	if err := os.Chdir(home); err != nil {
		return "", "", fmt.Errorf("cannot enter %s: %w", home, err)
	}
	if config.Get("GOFAST_JSRUN") == "" {
		if _, err := os.Stat(filepath.Join(home, "jsrun", "akrun.js")); err != nil {
			fmt.Fprintf(os.Stderr, "gofast serve: WARNING: %s has no jsrun\\akrun.js — versions that need the local node run will answer 422\n", home)
		} else if _, err := os.Stat(filepath.Join(home, "jsrun", "node_modules", "@babel", "parser")); err != nil {
			fmt.Fprintf(os.Stderr, "gofast serve: WARNING: %s\\jsrun has no node_modules — run `npm ci` there, or every new SBSD build answers 422\n", home)
		}
	}
	for _, p := range []string{"sbsd_builds.json", "sbsdstatic"} {
		if _, err := os.Stat(filepath.Join(home, p)); err != nil {
			fmt.Fprintf(os.Stderr, "gofast serve: WARNING: %s has no %s — copy the package's seed\\ into it, or every new SBSD build answers 422\n", home, p)
		}
	}
	return home, envFile, nil
}
