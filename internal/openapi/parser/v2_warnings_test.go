package parser

import (
	"slices"
	"strings"
	"testing"
)

func TestSwagger2Warnings(t *testing.T) {
	res, err := parseFile(t, "swagger.yaml", `swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
paths:
  /tsv:
    get:
      parameters:
        - {name: tabs, in: query, type: array, collectionFormat: tsv, items: {type: string}}
      responses:
        "200": {description: ok}
  /form:
    post:
      consumes: [multipart/form-data]
      parameters:
        - {name: tags, in: formData, type: array, collectionFormat: pipes, items: {type: string}}
        - {name: note, in: formData, type: string}
      responses:
        "200": {description: ok}
  /both:
    post:
      parameters:
        - {name: payload, in: body, schema: {type: object}}
        - {name: note, in: formData, type: string}
      responses:
        "200": {description: ok}
`)
	if err != nil {
		t.Fatal(err)
	}
	for _, parts := range [][]string{
		{"GET /tsv", `parameter "tabs"`, "collectionFormat tsv"},
		{"POST /form", `form field "tags"`, "collectionFormat pipes"},
		{"POST /both", "formData parameters", "body parameter"},
	} {
		if !slices.ContainsFunc(res.Warnings, func(w string) bool {
			return !slices.ContainsFunc(parts, func(p string) bool { return !strings.Contains(w, p) })
		}) {
			t.Errorf("no warning with %q in %q", parts, res.Warnings)
		}
	}
	if len(res.Warnings) != 3 {
		t.Errorf("warnings = %q, want 3", res.Warnings)
	}

	clean, err := parseFile(t, "swagger.yaml", `swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
paths:
  /form:
    parameters:
      - {name: x-shared, in: query, type: string}
    post:
      parameters:
        - {name: csv, in: query, type: array, collectionFormat: csv, items: {type: string}}
        - {name: ids, in: header, type: array, collectionFormat: pipes, items: {type: string}}
        - {name: tags, in: formData, type: array, items: {type: string}}
        - {name: multi, in: formData, type: array, collectionFormat: multi, items: {type: string}}
        - {name: note, in: formData, type: string}
      responses:
        "200": {description: ok}
  /body:
    post:
      parameters:
        - {name: payload, in: body, schema: {type: object}}
      responses:
        "200": {description: ok}
`)
	if err != nil {
		t.Fatal(err)
	}
	if len(clean.Warnings) != 0 {
		t.Errorf("warnings = %q, want none", clean.Warnings)
	}
}

func TestHeaderParamsDifferingByCase(t *testing.T) {
	specs := map[string]string{
		"swagger 2.0": `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /p:
    parameters:
      - {name: X-Shared, in: header, type: string, default: path}
      - {name: x-shared, in: query, type: string, default: query}
      - {name: Q, in: query, type: string, default: upper}
      - {name: X-B, in: header, type: string, default: b}
    get:
      parameters:
        - {name: x-shared, in: header, type: string, default: op}
        - {name: q, in: query, type: string, default: lower}
        - {name: x-a, in: header, type: string, default: a}
      responses:
        "200": {description: ok}
`,
		"openapi 3.0": `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /p:
    parameters:
      - {name: X-Shared, in: header, schema: {type: string}, example: path}
      - {name: x-shared, in: query, schema: {type: string}, example: query}
      - {name: Q, in: query, schema: {type: string}, example: upper}
      - {name: X-B, in: header, schema: {type: string}, example: b}
    get:
      parameters:
        - {name: x-shared, in: header, schema: {type: string}, example: op}
        - {name: q, in: query, schema: {type: string}, example: lower}
        - {name: x-a, in: header, schema: {type: string}, example: a}
      responses:
        "200": {description: ok}
`,
	}
	for version, src := range specs {
		t.Run(version, func(t *testing.T) {
			res, err := parseFile(t, "spec.yaml", src)
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Warnings) != 0 {
				t.Errorf("warnings = %q, want none", res.Warnings)
			}
			var got []string
			for _, p := range res.Spec.Operations[0].Parameters {
				got = append(got, string(p.Location)+" "+p.Name+" "+p.Example.Value.(string))
			}
			want := []string{
				"header X-B b",
				"header x-a a",
				"header x-shared op",
				"query Q upper",
				"query q lower",
				"query x-shared query",
			}
			if !slices.Equal(got, want) {
				t.Errorf("parameters = %q, want %q", got, want)
			}
		})
	}
}
