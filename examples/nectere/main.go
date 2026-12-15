// Command nectere writes one operator-owned profile for the companion gate.yaml.
// The trusted pin is a literal argument. No input comes from the evidence file.
package main

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"unicode/utf8"
)

type profile struct {
	Workspace      string   `json:"workspace"`
	Command        []string `json:"command"`
	WriteDirs      []string `json:"write_dirs"`
	MemoryBytes    int64    `json:"memory_bytes"`
	CPUPercent     int      `json:"cpu_percent"`
	TimeoutSeconds int      `json:"timeout_seconds"`
}

func main() {
	workspace := flag.String("workspace", "", "absolute path to the dedicated evidence directory")
	pin := flag.String("pin", "", "independently retained lowercase claim SHA-256")
	out := flag.String("out", "", "new absolute profile path outside the workspace")
	flag.Parse()
	if flag.NArg() != 0 {
		flag.Usage()
		os.Exit(1)
	}
	if err := generate(*workspace, *pin, *out); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func generate(workspace, pin, out string) error {
	digest, err := hex.DecodeString(pin)
	if err != nil || len(digest) != 32 || hex.EncodeToString(digest) != pin {
		return errors.New("-pin must be 64 lowercase hexadecimal characters")
	}
	for _, path := range []string{workspace, out} {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path || !utf8.ValidString(path) {
			return errors.New("-workspace and -out must be clean absolute paths")
		}
	}
	workspace, err = filepath.EvalSymlinks(workspace)
	if err != nil {
		return err
	}
	info, err := os.Stat(workspace)
	if err != nil {
		return err
	}
	if !info.IsDir() || workspace == "/" || !utf8.ValidString(workspace) {
		return errors.New("-workspace must be a dedicated directory below /")
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(out))
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(workspace, parent)
	if err != nil || filepath.IsLocal(rel) {
		return errors.New("store the operator profile outside the evidence workspace")
	}

	profiles := map[string]profile{
		"instantia-gate": {
			Workspace: workspace,
			Command:   []string{"/usr/bin/instantia", "gate", "-proof", "/workspace/evidence.json", "-pin", pin},
			WriteDirs: []string{}, MemoryBytes: 256 << 20, CPUPercent: 100, TimeoutSeconds: 30,
		},
	}
	f, err := os.OpenFile(filepath.Join(parent, filepath.Base(out)), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	return errors.Join(enc.Encode(profiles), f.Close())
}
