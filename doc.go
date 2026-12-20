// Package jsondiffpatch diffs and patches JSON values in jsondiffpatch's delta
// format, the same deltas the JavaScript library jsondiffpatch (0.7.7) makes.
//
// A delta made here can be applied, reversed or shown by jsondiffpatch in a
// browser or Node, and the other way round. With [ParseJSON] and [Marshal] the
// delta JSON is byte for byte the one jsondiffpatch writes, key order included.
//
//	left, _ := jsondiffpatch.ParseJSON([]byte(`{"name":"Ada","langs":["en","fr"]}`))
//	right, _ := jsondiffpatch.ParseJSON([]byte(`{"name":"Ada Lovelace","langs":["en","fr","it"]}`))
//	delta := jsondiffpatch.Diff(left, right)
//	// {"name":["Ada","Ada Lovelace"],"langs":{"2":["it"],"_t":"a"}}
//	patched, err := jsondiffpatch.Patch(jsondiffpatch.Clone(left), delta)
//	original, err := jsondiffpatch.Unpatch(patched, delta)
//
// Values are what JSON decodes to: nil, bool, numbers (any Go number type),
// string, slices, map[string]any and *Object (an object that keeps its key
// order; ParseJSON returns it). time.Time values are compared as dates.
//
// Options cover jsondiffpatch's: an object hash to match items in arrays,
// move detection, text diffs for long strings (diff-match-patch, built in and
// giving the same patch text as JavaScript), property filters and smaller
// deltas without old values. [JSONPatch] turns a delta into RFC 6902 JSON Patch
// operations, like jsondiffpatch's jsonpatch formatter.
package jsondiffpatch
