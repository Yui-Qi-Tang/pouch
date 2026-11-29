# Strict JSON checks

`encoding/json` keeps the last of two duplicate keys, matches field names
case-insensitively and stops at the first value. A document can therefore mean
one thing to Pouch and another to a reader that keeps the first key or rejects
aliases. `strictjson` rejects those documents first. It depends only on the
standard library.

`Check(raw, rules)` requires exactly one JSON value that follows `rules`.
`Decode(raw, dest, rules)` also decodes into `dest` with unknown fields
rejected, then requires `dest` to encode back to the same document. That
round trip catches missing fields, case aliases of field names and values of
another type.

| `Rules` field | Meaning |
|---|---|
| `MaxBytes` | Largest accepted document. Invalid UTF-8 fails the same check. |
| `MaxDepth` | Deepest accepted nesting; the root value is at depth 0. |
| `FoldKeys` | Treat keys that differ only in case as duplicates. Leave it off where map keys are opaque IDs or paths. |
| `ASCIIKeys` | Reject keys with non-ASCII characters. |
| `ObjectRoot` | Require the root to be an object. |
| `AllowNull` | Reports whether a null may be the value of a given object key; the key is empty for the root and array elements. Nil rejects every null. |

A failure is an `*Error` whose `Kind` names the broken rule, with `Key` set for
a duplicate or non-ASCII key and `Err` holding the `encoding/json` error when
there is one. Callers map the kind to their own codes and messages; this
package defines no wire format.

| Caller | Rules |
|---|---|
| `validation` authorities and packages | 4 MiB, depth 32, folded ASCII keys, object root, null only for `return`; `Decode` |
| `candidate` inputs | 4 MiB, depth 32, exact keys, object root, no null; `Decode` |
| `run` source manifests | 4 MiB, depth 32, folded keys, nulls allowed; `Decode` |
| `projection` graphs and sidecars | 4 MiB, depth 32, folded keys, object root, nulls allowed; `Check` |
| `automata.Verify` saved bundles | 64 MiB, depth 32, folded keys, object root, nulls allowed; `Check` before its own decoding |

The AHE adapter and its CLI configuration keep their own decoders until the
Pouch–AHE contract is settled.
