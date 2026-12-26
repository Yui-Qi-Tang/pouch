package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/Yui-Qi-Tang/pouch/internal/automata"
	"github.com/Yui-Qi-Tang/pouch/internal/presentation"
	"github.com/Yui-Qi-Tang/pouch/internal/run"
	"github.com/Yui-Qi-Tang/pouch/internal/sat"
	"github.com/Yui-Qi-Tang/pouch/internal/validation"
)

func automatonPrepare(args []string, out, errout io.Writer) error {
	f := flags("automaton-prepare", errout)
	spec := f.String("spec", "", "caller-declared lattice gas spec JSON")
	hash := f.String("sha256", "", "caller-pinned exact spec digest")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 || *spec == "" || *hash == "" {
		return errors.New("automaton spec and digest required")
	}
	raw, err := read(*spec, validation.MaxBytes)
	if err != nil {
		return err
	}
	authority, err := automata.Prepare(raw, *hash)
	if err != nil {
		return err
	}
	_, err = out.Write(authority)
	return err
}

// solveAutomaton uses the exit codes of solve: 0 for a complete result, 1 for a
// rejected one, and 2 for incomplete work or errors.
func solveAutomaton(ctx context.Context, args []string, out, errout io.Writer) int {
	f := flags("solve-automaton", errout)
	authority := f.String("authority", "", "caller-owned automaton authority JSON")
	hash := f.String("authority-sha256", "", "caller-pinned exact authority digest")
	request := f.String("request-id", "", "caller-selected request ID")
	sources := f.String("sources", "", "source manifest")
	dir := f.String("out", "", "new result directory")
	solver := f.String("solver", "", "CaDiCaL executable")
	solverHash := f.String("solver-sha256", "", "pinned solver SHA-256")
	checker := f.String("checker", "", "DRAT-trim executable")
	checkerHash := f.String("checker-sha256", "", "pinned checker SHA-256")
	timeout := f.Duration("timeout", 2*time.Minute, "whole search and verification budget; search stops at 90% so verification can finish")
	queryTimeout := f.Duration("query-timeout", 10*time.Second, "budget shared by the solver and checker of one query")
	maxQueries := f.Int("max-queries", 10000, "solver call resource limit")
	maxVariables := f.Int("max-variables", 100000, "variables per formula")
	maxClauses := f.Int("max-clauses", 1000000, "clauses per formula")
	maxLiterals := f.Int("max-literals", 4000000, "literals per formula")
	maxInputBytes := f.Int("max-input-bytes", 16<<20, "bytes of each saved formula file")
	maxOutputBytes := f.Int64("max-output-bytes", 16<<20, "bytes of each solver and checker output stream")
	discardSATProof := f.Bool("discard-sat-proof", false, "delete the unchecked DRAT proof of each verified SAT query; UNSAT proofs are kept")
	maxProofBytes := f.Int64("max-proof-bytes", 64<<20, "bytes of a DRAT proof; a larger proof is not checked")
	maxOrbitSteps := f.Int("max-orbit-steps", 100000, "steps walked to confirm a choice-free run")
	if e := f.Parse(args); e != nil {
		return 2
	}
	if f.NArg() != 0 || *authority == "" || *hash == "" || *request == "" || *sources == "" || *dir == "" || *timeout <= 0 || *queryTimeout <= 0 || *maxQueries <= 0 || *maxVariables <= 0 || *maxClauses <= 0 || *maxLiterals <= 0 || *maxInputBytes <= 0 || *maxOutputBytes <= 0 || *maxProofBytes <= 0 || *maxOrbitSteps <= 0 {
		fmt.Fprintln(errout, "required inputs or limits missing")
		return 2
	}
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	raw, e := read(*authority, validation.MaxBytes)
	if e != nil {
		fmt.Fprintln(errout, e)
		return 2
	}
	a, e := automata.NewAuthority(raw, *hash)
	if e != nil {
		fmt.Fprintln(errout, e)
		return 2
	}
	if a.RequestID() != *request {
		fmt.Fprintln(errout, "caller request mismatch")
		return 2
	}
	manifest, content, e := run.ReadSources(a.SourceBinding(), *hash, *request, *sources)
	if e != nil {
		fmt.Fprintln(errout, e)
		return 2
	}
	if e := os.Mkdir(*dir, 0755); e != nil {
		fmt.Fprintln(errout, "output directory must be new:", e)
		return 2
	}
	in, e := run.SaveInputs(run.Inputs{AuthorityRaw: raw, Sources: manifest, Content: content}, *dir)
	if e != nil {
		fmt.Fprintln(errout, e)
		return 2
	}
	runner, e := sat.New(sat.Config{SolverPath: *solver, SolverSHA256: *solverHash, CheckerPath: *checker, CheckerSHA256: *checkerHash, ArtifactDir: filepath.Join(*dir, "solver"), Timeout: *queryTimeout, MaxVariables: *maxVariables, MaxClauses: *maxClauses, MaxLiterals: *maxLiterals, MaxInputBytes: *maxInputBytes, MaxOutputBytes: *maxOutputBytes, MaxProofBytes: *maxProofBytes, DiscardSATProof: *discardSATProof})
	if e != nil {
		fmt.Fprintln(errout, e)
		return 2
	}
	searchCtx, stopSearch := searchContext(ctx, *timeout)
	defer stopSearch()
	// Errors are checked at the end, after the partial evidence is saved and sealed.
	result, searchErr := automata.Search(searchCtx, a, runner, automata.WithMaxQueries(*maxQueries), automata.WithMaxVariables(*maxVariables), automata.WithMaxClauses(*maxClauses), automata.WithMaxLiterals(*maxLiterals), automata.WithMaxOrbitSteps(*maxOrbitSteps))
	bundle, certErr := automata.Certify(ctx, a, *hash, in.Sources, result)
	if *discardSATProof {
		bundle.Diagnostics = append(bundle.Diagnostics, automata.SATProofsNotRetained)
	}
	encoded, e := json.MarshalIndent(bundle, "", "  ")
	if e != nil {
		fmt.Fprintln(errout, e)
		return 2
	}
	if e := saveGovernanceFile(*dir, "bundle.json", append(encoded, '\n')); e != nil {
		fmt.Fprintln(errout, e)
		return 2
	}
	var html bytes.Buffer
	if e := presentation.RenderAutomaton(&html, bundle); e != nil {
		fmt.Fprintln(errout, e)
		return 2
	}
	if e := saveGovernanceFile(*dir, "index.html", html.Bytes()); e != nil {
		fmt.Fprintln(errout, e)
		return 2
	}
	if e := run.Seal(*dir); e != nil {
		fmt.Fprintln(errout, e)
		return 2
	}
	summary := struct {
		Status         automata.Status         `json:"status"`
		Complete       bool                    `json:"complete"`
		LongerRunSteps *int                    `json:"longer_run_steps,omitempty"`
		RecoveryStatus automata.RecoveryStatus `json:"recovery_status"`
		Reason         automata.Reason         `json:"reason,omitempty"`
		Queries        int                     `json:"queries"`
		Bundle         string                  `json:"bundle"`
	}{bundle.Status, bundle.Complete, nil, bundle.RecoveryStatus, bundle.Reason, len(result.Queries), "bundle.json"}
	if result.LongerRun != nil {
		steps := len(result.LongerRun.Choices)
		summary.LongerRunSteps = &steps
	}
	if e := output(out, summary); e != nil {
		fmt.Fprintln(errout, e)
		return 2
	}
	switch {
	case certErr != nil:
		fmt.Fprintln(errout, certErr)
		if bundle.Status == automata.StatusRejected {
			return 1
		}
		return 2
	case searchErr != nil:
		fmt.Fprintln(errout, searchErr)
		return 2
	case !bundle.Complete:
		return 2
	}
	return 0
}

// verifyAutomaton uses the exit codes of verify: 0 when the saved claims hold,
// 1 for a rejected authority or bundle, and 2 for usage or I/O errors.
func verifyAutomaton(ctx context.Context, args []string, out, errout io.Writer) int {
	f := flags("automaton-verify", errout)
	authority := f.String("authority", "", "caller-owned automaton authority JSON")
	hash := f.String("authority-sha256", "", "caller-pinned exact authority digest")
	request := f.String("request-id", "", "caller-selected request ID")
	file := f.String("bundle", "", "saved automaton bundle JSON")
	timeout := f.Duration("timeout", 2*time.Minute, "whole verification budget")
	if e := f.Parse(args); e != nil {
		return 2
	}
	if f.NArg() != 0 || *authority == "" || *hash == "" || *request == "" || *file == "" || *timeout <= 0 {
		fmt.Fprintln(errout, "required inputs missing")
		return 2
	}
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	raw, e := read(*authority, validation.MaxBytes)
	if e != nil {
		fmt.Fprintln(errout, e)
		return 2
	}
	saved, e := read(*file, automata.MaxBundleBytes)
	if e != nil {
		fmt.Fprintln(errout, e)
		return 2
	}
	a, e := automata.NewAuthority(raw, *hash)
	if e != nil {
		fmt.Fprintln(errout, e)
		return rejectionCode(e)
	}
	receipt, e := automata.Verify(ctx, a, *hash, *request, saved)
	if e != nil {
		fmt.Fprintln(errout, e)
		return rejectionCode(e)
	}
	if e := output(out, receipt); e != nil {
		fmt.Fprintln(errout, e)
		return 2
	}
	return 0
}

func rejectionCode(err error) int {
	var rejection *validation.Rejection
	if errors.As(err, &rejection) {
		return 1
	}
	return 2
}
