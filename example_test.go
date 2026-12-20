package jsondiffpatch_test

import (
	"fmt"

	jsondiffpatch "github.com/Abdulmoueed6Alvi/go-jsondiffpatch"
)

func Example() {
	left, _ := jsondiffpatch.ParseJSON([]byte(`{"name":"Ada","langs":["en","fr"],"age":36}`))
	right, _ := jsondiffpatch.ParseJSON([]byte(`{"name":"Ada Lovelace","langs":["en","fr","it"],"age":36}`))

	delta := jsondiffpatch.Diff(left, right)
	text, _ := jsondiffpatch.Marshal(delta)
	fmt.Println(string(text))

	patched, _ := jsondiffpatch.Patch(jsondiffpatch.Clone(left), delta)
	text, _ = jsondiffpatch.Marshal(patched)
	fmt.Println(string(text))
	// Output:
	// {"name":["Ada","Ada Lovelace"],"langs":{"2":["it"],"_t":"a"}}
	// {"name":"Ada Lovelace","langs":["en","fr","it"],"age":36}
}

func ExampleDiffPatcher_objectHash() {
	dp := jsondiffpatch.New(jsondiffpatch.Options{
		ObjectHash: func(item any, _ int) any {
			if o, ok := item.(*jsondiffpatch.Object); ok {
				id, _ := o.Get("id")
				return id
			}
			return nil
		},
	})
	left, _ := jsondiffpatch.ParseJSON([]byte(`[{"id":1,"done":false},{"id":2,"done":false}]`))
	right, _ := jsondiffpatch.ParseJSON([]byte(`[{"id":2,"done":true},{"id":1,"done":false}]`))
	text, _ := jsondiffpatch.Marshal(dp.Diff(left, right))
	fmt.Println(string(text))
	// Output: {"0":{"done":[false,true]},"_t":"a","_1":["",0,3]}
}

func ExampleJSONPatch() {
	delta := jsondiffpatch.Diff(
		map[string]any{"title": "Draft", "tags": []any{"go"}},
		map[string]any{"title": "Final", "tags": []any{"go", "json"}},
	)
	ops, _ := jsondiffpatch.JSONPatch(delta)
	text, _ := jsondiffpatch.Marshal(ops)
	fmt.Println(string(text))
	// Output: [{"op":"add","path":"/tags/1","value":"json"},{"op":"replace","path":"/title","value":"Final"}]
}

func ExampleOptions_textDiff() {
	dp := jsondiffpatch.New(jsondiffpatch.Options{TextDiff: true})
	before := "Go is an open source programming language that makes it simple to build secure, scalable systems."
	after := "Go is an open source programming language that makes it easy to build secure, scalable systems."
	delta := dp.Diff(before, after)
	fmt.Printf("%q\n", delta.([]any)[0])
	patched, _ := dp.Patch(before, delta)
	fmt.Println(patched == after)
	// Output:
	// "@@ -53,14 +53,12 @@\n  it \n-simple\n+easy\n  to \n"
	// true
}
