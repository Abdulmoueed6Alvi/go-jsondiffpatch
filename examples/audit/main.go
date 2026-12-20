// An audit log: store the delta of every change to a record, then show or undo
// any of them. The same deltas can be shown in a browser with jsondiffpatch's
// HTML formatter.
//
//	go run ./examples/audit
package main

import (
	"fmt"
	"log"

	jsondiffpatch "github.com/Abdulmoueed6Alvi/go-jsondiffpatch"
)

func must[T any](v T, err error) T {
	if err != nil {
		log.Fatal(err)
	}
	return v
}

func main() {
	// Items in "lines" are matched by their sku, so a moved line is a move.
	bySKU := func(item any, _ int) any {
		if o, ok := item.(*jsondiffpatch.Object); ok {
			sku, _ := o.Get("sku")
			return sku
		}
		return nil
	}
	// Long strings are stored as small text diffs in the log.
	dp := jsondiffpatch.New(jsondiffpatch.Options{ObjectHash: bySKU, TextDiff: true})
	// JSON Patch has no text diffs, so that view uses a patcher without them.
	plain := jsondiffpatch.New(jsondiffpatch.Options{ObjectHash: bySKU})

	versions := []string{
		`{"status":"draft","note":"Deliver to the side door, ring twice. The code for the gate is on the invoice.","lines":[{"sku":"A1","qty":1},{"sku":"B2","qty":3}]}`,
		`{"status":"paid","note":"Deliver to the side door, ring twice. The code for the gate is on the invoice.","lines":[{"sku":"B2","qty":2},{"sku":"A1","qty":1}]}`,
		`{"status":"shipped","note":"Deliver to the front door, knock twice. The code for the gate is on the invoice.","lines":[{"sku":"B2","qty":2},{"sku":"A1","qty":1},{"sku":"C3","qty":1}]}`,
	}
	var docs []any
	for _, v := range versions {
		docs = append(docs, must(jsondiffpatch.ParseJSON([]byte(v))))
	}

	var changes []jsondiffpatch.Delta
	for i := 1; i < len(docs); i++ {
		delta := dp.Diff(docs[i-1], docs[i])
		changes = append(changes, delta)
		fmt.Printf("change %d: %s\n", i, must(jsondiffpatch.Marshal(delta)))
		ops := must(jsondiffpatch.JSONPatch(plain.Diff(docs[i-1], docs[i])))
		if len(ops) > 0 {
			fmt.Printf("  as JSON Patch: %s\n", must(jsondiffpatch.Marshal(ops)))
		}
	}

	// Undo the last change.
	current := jsondiffpatch.Clone(docs[len(docs)-1])
	previous := must(dp.Unpatch(current, changes[len(changes)-1]))
	fmt.Printf("after undo: %s\n", must(jsondiffpatch.Marshal(previous)))
}
