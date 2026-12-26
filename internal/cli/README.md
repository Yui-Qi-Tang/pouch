# CLI outputs and status values

`Run(ctx, args, stdout, stderr) int` returns a process exit code. It does not
return an AHE Go struct. JSON is written to stdout; errors normally go to
stderr. The current handlers also construct concrete dependencies and arrange
workflows. They have not yet been reduced to a provider-neutral service layer.

For `ahe-read`, the current data flow is:

```text
CLI flags/config → ahe.ReadSnapshot → ahe.Snapshot → JSON on stdout
```

This output is the adapter-defined structure. `solve` uses a separate local
authority/source-manifest input contract. There is no automatic source-to-rule
conversion between the two commands.

## Output by command

| Command | Successful stdout | Meaning |
|---|---|---|
| `version` | Plain `pouch 0.1.0-dev` text | Executable version. |
| `solve` | `{status, complete, paths, queries, bundle}` | `status`/`complete` come from [run.Bundle](../run/README.md); paths and queries are counts, and bundle is the relative `bundle.json` filename. This is not the full result. |
| `project` | `projection.Matrix` | Evidence incidence projection; see [projection-format.md](../../docs/projection-format.md). |
| `verify` | `validation.Receipt` | Successful original-rule model-package validation. No `status` field is added to this receipt. |
| `render` | `{status: "RENDERED", verification: "saved claims only; no re-verification"}` | HTML was rendered. No renewed proof/receipt validation. |
| `automaton-prepare` | `pouch-automaton/v1` authority JSON | Rule tables of a caller-declared lattice gas. See [automata](../automata/README.md). |
| `solve-automaton` | Summary JSON; result directory with `pouch-automaton-bundle/v1` and `index.html` | Searches an automaton authority. `longer_run_steps` appears when a run longer than the forward limit reaches the goal. Exit codes follow `solve`. |
| `automaton-verify` | `pouch-automaton-receipt/v1` | Saved claims match a recomputation from the caller's authority. No solver is run. Exit codes follow `verify`. |
| `candidate-prepare` | v1 validation authority JSON | Compiled caller-declared options and constraints. |
| `candidate-materialize` | `pouch-materialization/v1` | New rendered files/patch; `runtime_status=NOT_RUN`, no execution. |
| `candidate-bind-runtime` | `pouch-runtime-binding/v1` | `RECORDED_CHECKS_PASS` checks pinned observations, not fresh execution. |
| `ahe-discover` | List of `{name, input_schema_sha256, input_schema}` | Discovered tool schemas, no tool-call permission granted. |
| `ahe-read` | [ahe.Snapshot](../ahe/README.md) | Direct JSON encoding of the adapter snapshot, including exact-byte base64 fields. |
| `ahe-check-sources` | `ahe.GovernanceCheck` (failure wraps it as `{status, governance}`) | Fresh pre-model check of `canonical_ids`, defaulting to `current-action/v1`; `--use-policy` can select grounded policy. |
| `ahe-stage` | `{status, pending, review}` | Pending source/proposal writes and exact native review; not admission. |
| `ahe-admit` | `{status, publication}` | Admission/readback outcome. Local validation and native receipts remain separate. |

After authority loading, a semantic package refusal from `verify` emits
`{status: "REJECTED", reason: <validation rejection code>}` and exits 1.
Authority-load rejection exits 1 with stderr, without that JSON envelope.
Reaching the reached-state budget is not a refusal: `verify` reports it on stderr
and exits 2, with no receipt.

## AHE wrapper statuses

Optional `solve --ahe-config ... --action-basis ... --action-basis-sha256 ...`
adds `model_status` and `governance_status` to the summary. Rejection or failure
of a check sets summary status to `GOVERNANCE_REJECTED` or
`GOVERNANCE_UNAVAILABLE`, `complete=false`, and exit 2. Model bundle status and
solver evidence remain separate. `NO_ACTIONS_BASIS_CHECKED` means a fresh
basis-only check, not native acceptance of an empty plan. Exact manifest and
response bytes plus result bindings are retained in `action-basis.json` and
`ahe-governance.json`. Preflight rejection retains that report before creating
any solver artifacts or model bundle.

`ahe-stage` and `ahe-admit` require the same pinned manifest flags. Policy comes
from those bytes, with no implicit default. A conflicting `--use-policy` is
rejected. Source/governance failures before a write report the specific
governance status; they are not uncertain deliveries or UNSAT. The admission
publication includes its latest check, bound to the exact package.

| Command / status | Meaning |
|---|---|
| stage: `AWAITING_EXTERNAL_APPROVAL` | Pending submission and review succeeded. External approval is still required. |
| stage: `RECONCILE_PENDING_SUBMISSION` | Submit returned an error; retain any pending receipts and reconcile the actual writes. This label alone does not prove a write occurred. |
| stage: `REVIEW_INCOMPLETE` | Submission succeeded but the review call/check failed. |
| admit: `ADMITTED_AND_READ_BACK` | Admission receipt and fresh readback both passed their checks. |
| admit: `DELIVERY_UNKNOWN` | Returned error wraps `ahe.ErrDeliveryUnknown`; a trustworthy write outcome is unavailable. |
| admit: `ADMISSION_RECEIVED_READBACK_INCOMPLETE` | An admission response was retained, but the remaining admission/readback flow failed without ErrDeliveryUnknown. |
| admit: `NOT_ADMITTED` | No admission response was retained and no delivery-unknown error was reported; includes pre-write rejection. |

Errors before these branches may produce only stderr, not a status envelope.
Do not interpret an absent stdout field as success or automatically retry a write.

## Exit codes and configuration

`0` means the command finished its own task; `ahe-stage` may still be awaiting
approval, and `render` may merely have displayed saved claims. `1` is used by
`verify` and `automaton-verify` for a rejected authority or saved result, and by
`solve` and `solve-automaton` for a rejected certification result. `2` covers
usage, operational errors and incomplete runs.
Currently `project`, `automaton-prepare`, candidate commands and AHE handlers map **all** returned errors to 2, including
semantic refusals. Thus exit codes are command-specific, not a universal
substitute for the result/status/receipt fields.

The local AHE connection config contains `query`, `intake`, and `endpoints`
profiles. Each has a `command` ([ahe.Command](../ahe/README.md)) and `pins`, a
tool-name → exact input-schema SHA-256 map. A read needs only query; stage also
uses intake/endpoints; admit uses endpoints/query. `ahe-discover` instead takes
the Command object directly. Credentials and local launcher paths are not
portable result metadata.

Search length bounds live in the authority. CLI `--max-paths` (default 1,000)
and `--max-queries` (10,000) are positive resource budgets. For `solve`
and `solve-automaton`, `--timeout` defaults to 2 minutes for search/certification.
Search stops at 90% of it, so certification can still check the answers found so far. `--query-timeout` defaults
to 10 seconds per query, shared by its solver and checker. `--max-output-bytes`
(16 MiB) limits each solver and checker output stream, and `--max-proof-bytes`
(64 MiB) the DRAT proof given to the checker. AHE `--timeout` defaults to 1 minute. Duration flags
use Go duration strings, e.g. `10s`; none of these limits proves no solution.

Implementation: [cli.go](cli.go), [ahe.go](ahe.go), [candidate.go](candidate.go), [automaton.go](automaton.go).

## Candidate commands

`candidate-prepare` emits a validation authority JSON. `candidate-materialize`
emits a `pouch-materialization/v1` record and a new artifact directory;
`candidate-bind-runtime` emits `pouch-runtime-binding/v1`. All return 0 only on
completion, 2 on input rejection or error. Their flags and fields are defined
in [the candidate package](../candidate/README.md). Rejections are stderr errors,
not the `verify` command's `REJECTED` JSON envelope. They do not alter AHE state.
