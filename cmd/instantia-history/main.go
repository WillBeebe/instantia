// Command instantia-history signs and verifies a single observer's decision DAG.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"github.com/WillBeebe/instantia/history"
	"github.com/WillBeebe/nexum/v3/nex"
)

const usage = `instantia-history commands
  keygen -key NEW_FILE
  append -key FILE -state DIR -in BATCH.ndjson [-root PREVIOUS_ROOT] [-out NEW_DIR]
  verify -state DIR -root EXPECTED_ROOT [-in FULL.ndjson]
  export -state DIR -root EXPECTED_ROOT -out NEW_DIR
Use -in - for stdin. Retain each new root independently.`

type report struct {
	Root  string `json:"root"`
	Nodes int    `json:"nodes"`
	Added int    `json:"added"`
}

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "instantia-history:", err)
		os.Exit(1)
	}
}

func run(args []string, in io.Reader, out io.Writer) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		_, err := fmt.Fprintln(out, usage)
		return err
	}
	cmd := args[0]
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var keyPath, stateDir, source, root, dest string
	if cmd == "keygen" || cmd == "append" {
		fs.StringVar(&keyPath, "key", "", "")
	}
	if cmd == "append" || cmd == "verify" {
		fs.StringVar(&source, "in", "", "")
	}
	if cmd == "append" || cmd == "export" {
		fs.StringVar(&dest, "out", "", "")
	}
	if cmd != "keygen" {
		fs.StringVar(&stateDir, "state", "", "")
		fs.StringVar(&root, "root", "", "")
	}
	if fs.Parse(args[1:]) != nil || fs.NArg() != 0 {
		return errors.New(usage)
	}
	switch cmd {
	case "keygen":
		if keyPath == "" {
			return errors.New(usage)
		}
		if err := outside(keyPath); err != nil {
			return err
		}
		key, err := nex.NewIdentity()
		if err != nil {
			return err
		}
		pub, err := key.Public()
		if err != nil {
			return err
		}
		if err := writeNew(keyPath, key); err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(map[string]string{"author": pub.ID()})
	case "append":
		if source == "" || keyPath == "" {
			return errors.New(usage)
		}
	case "verify", "export":
		if root == "" || (cmd == "export" && dest == "") {
			return errors.New(usage)
		}
	default:
		return errors.New(usage)
	}
	if stateDir == "" {
		return errors.New(usage)
	}
	var batch []history.Event
	if source != "" {
		if source != "-" {
			f, err := os.Open(source)
			if err != nil {
				return errors.New("cannot open input")
			}
			defer f.Close()
			in = f
		}
		var err error
		batch, err = history.Read(in)
		if err != nil {
			return err
		}
	}
	var key nex.Identity
	if cmd == "append" {
		if err := outside(keyPath); err != nil {
			return err
		}
		if err := readCanonical(keyPath, 4096, &key); err != nil {
			return errors.New("invalid observer key or file permissions")
		}
		if err := os.Mkdir(stateDir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return errors.New("cannot create state directory")
		}
	}
	info, err := os.Lstat(stateDir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return errors.New("use a private state directory (0700)")
	}
	// Lock the directory itself across verification, append and atomic rename.
	dir, err := os.Open(stateDir)
	if err != nil {
		return errors.New("cannot open state")
	}
	defer dir.Close()
	if err = syscall.Flock(int(dir.Fd()), syscall.LOCK_EX); err != nil {
		return errors.New("cannot lock state")
	}
	if dest != "" {
		if _, err := os.Lstat(dest); !errors.Is(err, os.ErrNotExist) {
			return errors.New("export requires a new directory")
		}
	}
	path := filepath.Join(stateDir, "history.json")
	var state history.State
	err = readCanonical(path, 128<<20, &state)
	if err != nil {
		if cmd != "append" || root != "" || !errors.Is(err, os.ErrNotExist) {
			return errors.New("cannot load history")
		}
	} else if root == "" {
		return errors.New("retain and supply -root for subsequent appends")
	}
	before := len(state.Entries)
	var snap history.Snapshot
	if cmd == "append" {
		state, snap, err = history.Append(state, root, key, batch)
	} else {
		snap, err = history.Verify(state, root, batch)
	}
	if err != nil {
		return err
	}
	added := len(snap.Nodes) - before
	if added > 0 {
		if err := save(dir, path, state); err != nil {
			return err
		}
	}
	if err := json.NewEncoder(out).Encode(report{snap.Pins.Root, len(snap.Nodes), added}); err != nil {
		return err
	}
	if dest != "" {
		if err := os.Mkdir(dest, 0700); err != nil {
			return errors.New("state verified, export directory creation failed")
		}
		if err := writeNew(filepath.Join(dest, "nodes.json"), snap.Nodes); err != nil {
			return err
		}
		if err := writeNew(filepath.Join(dest, "pins.json"), snap.Pins); err != nil {
			return err
		}
	}
	return nil
}

// Resolve the key's parent before walking upward. A linked worktree has a
// .git file where an ordinary checkout has a directory.
func outside(path string) error {
	parent, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return errors.New("cannot resolve key directory")
	}
	parent, err = filepath.Abs(parent)
	if err != nil {
		return err
	}
	for {
		_, err := os.Lstat(filepath.Join(parent, ".git"))
		if !errors.Is(err, os.ErrNotExist) || filepath.Base(parent) == ".git" {
			return errors.New("keep the observer key outside Git worktrees")
		}
		if parent == filepath.Dir(parent) {
			return nil
		}
		parent = filepath.Dir(parent)
	}
}

func readCanonical(path string, limit int64, v any) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > limit {
		return errors.New("invalid private file")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil || !os.SameFile(info, stat) {
		return errors.New("input changed")
	}
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(raw)) > limit || json.Unmarshal(raw, v) != nil {
		return errors.New("invalid document")
	}
	want, err := json.Marshal(v)
	if err != nil || !bytes.Equal(raw, want) {
		return errors.New("noncanonical document")
	}
	return nil
}

func writeNew(path string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return errors.New("cannot create new private file")
	}
	_, err = f.Write(raw)
	return errors.Join(err, f.Sync(), f.Close())
}

func save(dir *os.File, path string, s history.State) error {
	raw, err := json.Marshal(s)
	if err != nil || len(raw) > 128<<20 {
		return errors.New("invalid or oversized history")
	}
	f, err := os.CreateTemp(dir.Name(), ".pending-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(raw)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	return dir.Sync()
}
