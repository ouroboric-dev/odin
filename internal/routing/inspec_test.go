package routing

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

// The shipped contract of "Example Studio": one operation.
const shippedContract = `openapi: 3.0.3
info: { title: Example Studio, version: 1.0.0 }
paths:
  /api/health:
    get:
      operationId: health
      responses:
        "200": { description: ok }
`

// The same contract with the two operations of a task: a list and a create of galleries.
const withGalleries = shippedContract + `  /api/galleries:
    parameters: []
    get:
      operationId: listGalleries
      responses:
        200: { description: ok }
    post:
      operationId: createGallery
      responses:
        "201": { description: created }
`

// The task's contract text, as a plan gives it: an OpenAPI document as JSON, with only the task's operations.
const galleriesText = `{"openapi": "3.0.3", "info": {"title": "galleries", "version": "1.0.0"}, "paths": {
  "/api/galleries": {"get": {"responses": {"200": {"description": "ok"}}}, "post": {"responses": {"201": {"description": "created"}}}}}}`

var notBreaking = Delta{Changed: true}

func contractChange(old, new string) Change {
	c := Change{Path: "repos/api/openapi.yaml", OldMode: "100644", NewMode: "100644"}
	if old != "" {
		c.Old = []byte(old)
	}
	if new != "" {
		c.New = []byte(new)
	}
	return c
}

func TestOperationsOfAnOpenAPIDocument(t *testing.T) {
	got, err := Operations([]byte(withGalleries))
	if want := []string{"GET /api/galleries", "POST /api/galleries", "GET /api/health"}; err != nil || !slices.Equal(got, want) {
		t.Fatalf("Operations() = %v, %v; want %v", got, err, want)
	}
	if got, err := Operations([]byte(galleriesText)); err != nil || !slices.Equal(got, []string{"GET /api/galleries", "POST /api/galleries"}) {
		t.Errorf("Operations() of a JSON document = %v, %v", got, err)
	}
	if got, err := Operations([]byte("openapi: 3.1.0\ninfo: { title: T, version: 1.0.0 }\n")); err != nil || len(got) != 0 {
		t.Errorf("Operations() of a document with no paths = %v, %v; want none", got, err)
	}
	for name, doc := range map[string]string{
		"not YAML":                          "openapi: [3.0.3\n",
		"no openapi field":                  "info: { title: T }\npaths: {}\n",
		"a list":                            "- openapi: 3.0.3\n",
		"paths is a list":                   "openapi: 3.0.3\npaths: [a, b]\n",
		"a path item is a string":           "openapi: 3.0.3\npaths:\n  /a: nothing\n",
		"a path item is a reference":        "openapi: 3.0.3\npaths:\n  /a:\n    $ref: other.yaml#/a\n",
		"a path that does not start with /": "openapi: 3.0.3\npaths:\n  a:\n    get: {}\n",
		"a method in capitals":              "openapi: 3.0.3\npaths:\n  /a:\n    GET: {}\n",
		"an operation that is not a map":    "openapi: 3.0.3\npaths:\n  /a:\n    get: yes\n",
		"a path given twice":                "openapi: 3.0.3\npaths:\n  /a:\n    get: {}\n  /a:\n    post: {}\n",
		"a method given twice":              "openapi: 3.0.3\npaths:\n  /a:\n    get: {}\n    get: {}\n",
		"two documents":                     "openapi: 3.0.3\npaths: {}\n---\nopenapi: 3.0.3\npaths:\n  /a:\n    get: {}\n",
		"empty":                             "",
	} {
		if got, err := Operations([]byte(doc)); err == nil {
			t.Errorf("%s: Operations() = %v, nil; want an error", name, got)
		}
	}
	// An extension beside the paths, and one in a path item, is not an operation.
	if got, err := Operations([]byte("openapi: 3.0.3\npaths:\n  x-note: later\n  /a:\n    x-owner: api\n    summary: A\n    get: {}\n")); err != nil || !slices.Equal(got, []string{"GET /a"}) {
		t.Errorf("Operations() with extensions = %v, %v", got, err)
	}
	if _, err := Operations([]byte("openapi: 3.0.3\n# " + strings.Repeat("x", MaxContractBytes) + "\n")); err == nil {
		t.Error("a document over the cap was read")
	}
}

// Review focus: the pointer-contract gate opens by itself only on this judgement, so every doubt must say no.
func TestAContractChangeIsInTheApprovedSpecOnlyWhenTheTasksTextHoldsIt(t *testing.T) {
	third := withGalleries + "  /api/galleries/{id}:\n    delete:\n      responses:\n        \"204\": { description: gone }\n"
	renamed := strings.Replace(withGalleries, "/api/galleries:", "/api/gallery:", 1)
	changedOnly := strings.Replace(shippedContract, "description: ok", "description: fine", 1)
	symlink := contractChange(shippedContract, withGalleries)
	symlink.NewMode = symlinkMode
	other := Change{Path: "repos/api/schemas.yaml", OldMode: "100644", NewMode: "100644"}
	cases := []struct {
		name    string
		changes []Change
		text    string
		d       Differ
		ok      bool
		why     string // a part of the reason when it is not
	}{
		{"the task's two operations", []Change{contractChange(shippedContract, withGalleries)}, galleriesText, &fakeDiff{delta: notBreaking}, true, ""},
		{"a change that adds and removes no operation", []Change{contractChange(shippedContract, changedOnly)}, galleriesText, &fakeDiff{delta: notBreaking}, true, ""},
		{"no contract text", []Change{contractChange(shippedContract, withGalleries)}, " \n", &fakeDiff{delta: notBreaking}, false, "has no contract text"},
		{"a text that is not OpenAPI", []Change{contractChange(shippedContract, withGalleries)}, "GET /api/galleries", &fakeDiff{delta: notBreaking}, false, "contract text can't be read"},
		{"an operation outside the text", []Change{contractChange(shippedContract, third)}, galleriesText, &fakeDiff{delta: notBreaking}, false, "DELETE /api/galleries/{id}"},
		{"a removed operation", []Change{contractChange(withGalleries, shippedContract)}, galleriesText, &fakeDiff{delta: notBreaking}, false, "removes GET /api/galleries"},
		{"a renamed path", []Change{contractChange(withGalleries, renamed)}, galleriesText, &fakeDiff{delta: notBreaking}, false, "removes GET /api/galleries"},
		{"a breaking change", []Change{contractChange(shippedContract, withGalleries)}, galleriesText, &fakeDiff{delta: Delta{Changed: true, Breaking: true}}, false, "breaking change"},
		{"no oasdiff", []Change{contractChange(shippedContract, withGalleries)}, galleriesText, nil, false, "no oasdiff"},
		{"an oasdiff that fails", []Change{contractChange(shippedContract, withGalleries)}, galleriesText, &fakeDiff{err: errors.New("exit 2")}, false, "oasdiff could not compare"},
		{"a contract that can't be read", []Change{contractChange(shippedContract, "openapi: [")}, galleriesText, &fakeDiff{delta: notBreaking}, false, "can't be read as OpenAPI"},
		{"a shipped contract that can't be read", []Change{contractChange("{", withGalleries)}, galleriesText, &fakeDiff{delta: notBreaking}, false, "can't be read as OpenAPI"},
		{"a contract added whole", []Change{contractChange("", withGalleries)}, galleriesText, &fakeDiff{delta: notBreaking}, false, "is new in this move"},
		{"a contract deleted", []Change{contractChange(withGalleries, "")}, galleriesText, &fakeDiff{delta: notBreaking}, false, "deletes"},
		{"a symlink", []Change{symlink}, galleriesText, &fakeDiff{delta: notBreaking}, false, "symlink"},
		{"a file that is not a contract", []Change{contractChange(shippedContract, withGalleries), other}, galleriesText, &fakeDiff{delta: notBreaking}, false, "repos/api/schemas.yaml"},
		{"no contract file", nil, galleriesText, &fakeDiff{delta: notBreaking}, false, "no contract file"},
		{"one good file and one that adds outside the text",
			[]Change{contractChange(shippedContract, withGalleries), {Path: "repos/api/admin.openapi.yaml", OldMode: "100644", NewMode: "100644", Old: []byte(shippedContract), New: []byte(third)}},
			galleriesText, &fakeDiff{delta: notBreaking}, false, "repos/api/admin.openapi.yaml"},
	}
	for _, c := range cases {
		got := InApprovedSpec(context.Background(), c.changes, c.text, c.d)
		if got.OK != c.ok {
			t.Errorf("%s: InApprovedSpec() = %+v, want OK %t", c.name, got, c.ok)
			continue
		}
		if !c.ok && (c.why == "" || !strings.Contains(got.Why, c.why) || len(got.Added) != 0) {
			t.Errorf("%s: the reason %q lacks %q, or operations are listed: %v", c.name, got.Why, c.why, got.Added)
		}
	}
	got := InApprovedSpec(context.Background(), []Change{contractChange(shippedContract, withGalleries)}, galleriesText, &fakeDiff{delta: notBreaking})
	if want := []string{"GET /api/galleries (repos/api/openapi.yaml)", "POST /api/galleries (repos/api/openapi.yaml)"}; !slices.Equal(got.Added, want) {
		t.Errorf("the operations added = %v, want %v", got.Added, want)
	}
}
