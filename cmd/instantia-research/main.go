// Command instantia-research runs Instantia's offline historical replay,
// neural reply probe, audit, decision matrix, prospective SSH-signed genesis,
// synthetic prioritization experiment, and Nectere contract checks in pure Go + Fari.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"

	"github.com/WillBeebe/instantia/research"
)

type multiFlag []string

func (m *multiFlag) String() string { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error {
	*m = append(*m, v)
	return nil
}

func parseSpecPairs(items []string) ([]research.SpecPair, error) {
	out := make([]research.SpecPair, 0, len(items))
	for _, item := range items {
		name, path, ok := strings.Cut(item, "=")
		if !ok || name == "" || path == "" {
			return nil, fmt.Errorf("expected NAME=PATH, got %q", item)
		}
		out = append(out, research.SpecPair{Name: name, Path: path})
	}
	return out, nil
}

func printPrettyJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

func cmdPilot(args []string) error {
	fs := flag.NewFlagSet("pilot", flag.ContinueOnError)
	var sources, repos multiFlag
	fs.Var(&sources, "source", "FORMAT=PATH (repeatable)")
	fs.Var(&repos, "repo", "ALIAS=PATH (repeatable)")
	ref := fs.String("ref", "origin/main", "Git ref to import")
	excludeFile := fs.String("exclude-file", "", "file of case-insensitive literal exclusions")
	outDir := fs.String("out", "", "new private output directory")
	keyPath := fs.String("key", "", "32-byte private key file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if len(sources) == 0 || *outDir == "" || *keyPath == "" {
		return errors.New("pilot requires --source, --out, and --key")
	}
	srcPairs, err := parseSpecPairs(sources)
	if err != nil {
		return err
	}
	repoPairs, err := parseSpecPairs(repos)
	if err != nil {
		return err
	}
	syscall.Umask(0o077)
	summary, err := research.RunPilot(srcPairs, repoPairs, *ref, *excludeFile, *outDir, *keyPath)
	if err != nil {
		return err
	}
	return printPrettyJSON(os.Stdout, summary)
}

func cmdTrain(args []string) error {
	fs := flag.NewFlagSet("train", flag.ContinueOnError)
	runDir := fs.String("run", "", "pilot run directory")
	keyPath := fs.String("key", "", "32-byte private key file")
	predictJSON := fs.String("predict", "", "JSON array of 1..5 decision-token arrays")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *runDir == "" || *keyPath == "" {
		return errors.New("train requires --run and --key")
	}
	syscall.Umask(0o077)
	key, err := research.Keyfile(*keyPath, false)
	if err != nil {
		return err
	}
	if *predictJSON != "" {
		prefix, err := research.DecodePrefixJSON(*predictJSON)
		if err != nil {
			return err
		}
		res, err := research.Predict(*runDir, key, prefix)
		if err != nil {
			return err
		}
		return printPrettyJSON(os.Stdout, res)
	}
	res, err := research.RunTrain(*runDir, key)
	if err != nil {
		return err
	}
	return printPrettyJSON(os.Stdout, res)
}

func cmdAudit(args []string) error {
	fs := flag.NewFlagSet("audit", flag.ContinueOnError)
	runDir := fs.String("run", "", "pilot run directory")
	keyPath := fs.String("key", "", "32-byte private key file")
	root := fs.String("root", "", "retained history root SHA-256")
	observer := fs.String("observer", "", "path to instantia-history binary")
	outDir := fs.String("out", "", "new output directory for audit decision batch")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *runDir == "" || *keyPath == "" || *root == "" || *observer == "" || *outDir == "" {
		return errors.New("audit requires --run, --key, --root, --observer, and --out")
	}
	syscall.Umask(0o077)
	res, err := research.RunAudit(*runDir, *keyPath, *root, *observer, *outDir)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(res)
}

func cmdMatrix(args []string) error {
	fs := flag.NewFlagSet("matrix", flag.ContinueOnError)
	runDir := fs.String("run", "", "pilot run directory")
	keyPath := fs.String("key", "", "32-byte private key file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *runDir == "" || *keyPath == "" {
		return errors.New("matrix requires --run and --key")
	}
	syscall.Umask(0o077)
	if err := research.BuildMatrix(*runDir, *keyPath); err != nil {
		return errors.New("Matrix generation failed. Check the private key and matching pilot files.")
	}
	fmt.Println("Created matrix.html with private, unencrypted metadata.")
	return nil
}

func cmdGenesis(args []string) error {
	if len(args) < 1 {
		return errors.New("usage: instantia-research genesis start|record|verify [flags]")
	}
	action := args[0]
	fs := flag.NewFlagSet("genesis "+action, flag.ContinueOnError)
	dir := fs.String("dir", "", "private exercise directory outside Git")
	observer := fs.String("observer", "", "path to instantia-history binary")
	root := fs.String("root", "", "retained root SHA-256")
	value := fs.Int("value", 0, "new integer setting (1..1000)")
	proposal := fs.String("proposal", "", "synthetic proposal explanation")
	decision := fs.String("decision", "", "synthetic decision explanation")
	var objectionSet bool
	var objectionVal string
	fs.Func("objection", "optional synthetic objection explanation", func(v string) error {
		objectionSet = true
		objectionVal = v
		return nil
	})
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if *dir == "" || *observer == "" {
		return errors.New("genesis requires --dir and --observer")
	}
	opts := research.GenesisOptions{
		Action:   action,
		Dir:      *dir,
		Observer: *observer,
		Root:     *root,
		Value:    *value,
		Proposal: *proposal,
		Decision: *decision,
	}
	if objectionSet {
		opts.Objection = &objectionVal
	}
	syscall.Umask(0o077)
	rep, err := research.RunGenesis(opts)
	if err != nil {
		return fmt.Errorf("genesis: %w", err)
	}
	return json.NewEncoder(os.Stdout).Encode(rep)
}

func cmdSelection(args []string) error {
	fs := flag.NewFlagSet("selection", flag.ContinueOnError)
	savePath := fs.String("save", "", "train and save new synthetic weights")
	rankPath := fs.String("rank", "", "recommend a zero-based index for stdin JSON")
	root := fs.String("root", ".", "Instantia repository or release root")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *savePath != "" && *rankPath != "" {
		return errors.New("--save and --rank are mutually exclusive")
	}
	syscall.Umask(0o077)
	if *rankPath != "" {
		idx, err := research.RankSelection(*rankPath, os.Stdin)
		if err != nil {
			return errors.New("invalid or inaccessible input, model or output")
		}
		return printPrettyJSON(os.Stdout, map[string]int{"index": idx})
	}
	rep, err := research.RunSelectionExperiment(*root, *savePath)
	if err != nil {
		return err
	}
	return printPrettyJSON(os.Stdout, rep)
}

// cmdField extracts a string field from a JSON object on stdin (supports dot paths like "result.public_key" or "root").
func cmdField(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: instantia-research field <dot.path>")
	}
	var cur any
	dec := json.NewDecoder(os.Stdin)
	dec.UseNumber()
	if err := dec.Decode(&cur); err != nil {
		return err
	}
	for _, key := range strings.Split(args[0], ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return fmt.Errorf("missing field %q", args[0])
		}
		cur, ok = m[key]
		if !ok {
			return fmt.Errorf("missing field %q", args[0])
		}
	}
	switch v := cur.(type) {
	case string:
		fmt.Println(v)
	default:
		fmt.Println(v)
	}
	return nil
}

func cmdCheckNectere(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: instantia-research check-nectere aggregate|recheck")
	}
	switch args[0] {
	case "aggregate":
		var doc struct {
			Status string `json:"status"`
			Result struct {
				Aggregate struct {
					WeightedMeanExactRatio string `json:"weighted_mean_exact_ratio"`
				} `json:"aggregate"`
			} `json:"result"`
		}
		if err := json.NewDecoder(os.Stdin).Decode(&doc); err != nil {
			return err
		}
		if !research.CheckNectereAggregate(doc.Status, doc.Result.Aggregate.WeightedMeanExactRatio) {
			return errors.New("expected four mismatches in eight examples")
		}
		fmt.Println("Nectere verified both signed cohorts and the failure ratio of 1/2.")
		return nil
	case "recheck":
		var doc struct {
			Status string `json:"status"`
			Result struct {
				Items []struct {
					ClaimID string `json:"claim_id"`
					Status  string `json:"status"`
				} `json:"items"`
			} `json:"result"`
		}
		if err := json.NewDecoder(os.Stdin).Decode(&doc); err != nil {
			return err
		}
		pairs := make([][2]string, len(doc.Result.Items))
		for i, item := range doc.Result.Items {
			pairs[i] = [2]string{item.ClaimID, item.Status}
		}
		if !research.CheckNectereRecheck(doc.Status, pairs) {
			return errors.New("unexpected downstream rechecks")
		}
		fmt.Println("Nectere plans to recheck the failure rate, then the release.")
		return nil
	default:
		return errors.New("usage: instantia-research check-nectere aggregate|recheck")
	}
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: instantia-research pilot|train|audit|matrix|genesis|selection|field|check-nectere [args...]")
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "pilot":
		err = cmdPilot(os.Args[2:])
	case "train":
		err = cmdTrain(os.Args[2:])
	case "audit":
		err = cmdAudit(os.Args[2:])
	case "matrix":
		err = cmdMatrix(os.Args[2:])
	case "genesis":
		err = cmdGenesis(os.Args[2:])
	case "selection":
		err = cmdSelection(os.Args[2:])
	case "field":
		err = cmdField(os.Args[2:])
	case "check-nectere":
		err = cmdCheckNectere(os.Args[2:])
	default:
		err = errors.New("unknown subcommand: " + os.Args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
