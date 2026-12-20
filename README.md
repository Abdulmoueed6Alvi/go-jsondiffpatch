# go-jsondiffpatch

Diff and patch JSON in Go, with the same deltas as the JavaScript library
[jsondiffpatch](https://github.com/benjamine/jsondiffpatch).

A delta made in Go can be applied, reversed or shown (with jsondiffpatch's HTML
or console formatters) in a browser or Node, and a delta made in JavaScript can
be applied in Go. The delta JSON is byte for byte the same as jsondiffpatch's,
key order included.

- Same delta format as jsondiffpatch 0.7.7: objects, arrays with LCS, moves,
  object hashes, text diffs for long strings
- Text diffs come from a built-in port of diff-match-patch, so the patch text
  matches `jsondiffpatch/with-text-diffs` exactly
- JSON Patch (RFC 6902) output, like jsondiffpatch's `jsonpatch` formatter
- Works on `encoding/json` values (`map[string]any`, `[]any`) and on ordered
  objects from `ParseJSON`
- No dependencies, Go 1.21 or newer

```sh
go get github.com/Abdulmoueed6Alvi/go-jsondiffpatch
```

## Use

```go
import jsondiffpatch "github.com/Abdulmoueed6Alvi/go-jsondiffpatch"

left, _ := jsondiffpatch.ParseJSON([]byte(`{"name":"Ada","langs":["en","fr"]}`))
right, _ := jsondiffpatch.ParseJSON([]byte(`{"name":"Ada Lovelace","langs":["en","fr","it"]}`))

delta := jsondiffpatch.Diff(left, right)
out, _ := jsondiffpatch.Marshal(delta)
// {"name":["Ada","Ada Lovelace"],"langs":{"2":["it"],"_t":"a"}}

patched, err := jsondiffpatch.Patch(jsondiffpatch.Clone(left), delta) // equal to right
original, err := jsondiffpatch.Unpatch(patched, delta)                // equal to left
undo, err := jsondiffpatch.Reverse(delta)
```

`Patch` and `Unpatch` change objects and arrays in place, as jsondiffpatch does.
Pass `Clone(value)` when you want to keep the original.

To read a delta that came from JavaScript, parse it with `ParseJSON` (or
`json.Unmarshal` into `any`) and pass it to `Patch`.

### Values

Any value that `encoding/json` decodes to works: `nil`, `bool`, `float64` (and
other Go numbers, `json.Number`), `string`, `[]any` and `map[string]any`.
`ParseJSON` gives `*Object` instead of maps, which keeps key order the way
`JSON.parse` does, so the delta comes out in the same order as in JavaScript.
`time.Time` values are compared and written as dates, like JavaScript `Date`s.

`Marshal` writes any of these as `JSON.stringify` would, numbers included
(`1e+21`, `0.000001`).

### Options

```go
dp := jsondiffpatch.New(jsondiffpatch.Options{
	// Match array items by id instead of by value, so edits and moves show up.
	ObjectHash: func(item any, index int) any {
		if o, ok := item.(*jsondiffpatch.Object); ok {
			id, _ := o.Get("id")
			return id
		}
		return nil
	},
	// Store long strings (60 characters or more) as small text diffs.
	TextDiff: true,
	// Leave some properties out of the diff.
	PropertyFilter: func(name string, ctx jsondiffpatch.Context) bool {
		return name != "updatedAt"
	},
})
delta := dp.Diff(left, right)
```

Every jsondiffpatch option is there: `ObjectHash`, `MatchByPosition`,
`NoMoveDetection`, `IncludeValueOnMove`, `TextDiff`, `TextDiffMinLength`,
`PropertyFilter`, `CloneDiffValues`, `CloneFunc` and `OmitRemovedValues`. The
zero `Options` is jsondiffpatch's default.

### JSON Patch

```go
ops, err := jsondiffpatch.JSONPatch(jsondiffpatch.Diff(left, right))
out, _ := jsondiffpatch.Marshal(ops)
// [{"op":"replace","path":"/name","value":"Ada Lovelace"},{"op":"add","path":"/langs/2","value":"it"}]
```

The operations are the ones jsondiffpatch's `jsonpatch` formatter gives, in the
same order. JSON Patch has no text diffs, so use a patcher without `TextDiff`
for this.

There is a fuller example in [examples/audit](examples/audit/main.go): an audit
log that stores the delta of every change and can undo any of them.

## How it is tested against jsondiffpatch

The tests in `compat_test.go` run jsondiffpatch 0.7.7 in Node next to the Go
code and compare the results:

- 72,000 random pairs of documents (nested objects, arrays with moves, object
  hashes, filters, text, numbers, Unicode) under 12 sets of options. Diff,
  patch, unpatch and reverse give the same results, and the delta JSON is the
  same byte for byte.
- Every Go delta is also applied by jsondiffpatch in JavaScript.
- 14,400 random text edits, emoji included, give the same text diff patch
  strings as `jsondiffpatch/with-text-diffs`, and patching fuzzy (changed) text
  gives the same result.

The comparison tests need Node 18 or newer:

```sh
cd testdata/js && npm ci && cd ../..
go test ./...
# more random documents
JSONDIFFPATCH_SEEDS=1-50 go test -run Random ./...
```

Without Node the comparison tests are skipped and the rest still run.

One difference on purpose: jsondiffpatch 0.7.7 can get `reverse` wrong for some
array deltas with moves (the reversed delta does not undo the change). The Go
version gives a reversed delta that does undo it. The tests check for this case
and accept it.

## Speed

On the machine the tests ran on, a small object diff takes about 3 µs, a text
diff of a 1 KB string about 40 µs (`go test -bench .`).

## Releasing

Go modules have no upload step: a version is a git tag. Publish a GitHub
release with a tag like `v0.1.0`, and `.github/workflows/release.yml` runs the
tests and asks the Go module proxy to fetch it, so `go get` and pkg.go.dev see
it right away.

## License

MIT. jsondiffpatch is MIT, by Benjamin Eidelman. The diff-match-patch port in
`internal/dmp` is Apache 2.0, from Google's diff-match-patch and the
@dmsnell/diff-match-patch fork that jsondiffpatch uses. See [LICENSE](LICENSE).
