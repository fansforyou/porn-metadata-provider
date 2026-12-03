// Command fixporndbspec repairs the broken ThePornDB OpenAPI spec.
//
// The upstream spec downloaded from The PornDB (see specs/porndb/README.md)
// has several defects that prevent OpenAPI 3.0 tooling (notably
// github.com/ogen-go/ogen) from consuming it:
//
//  1. GET /performers lists the "age_operation" query parameter twice (the
//     PerformerSearchRequestAgeOperation $ref is repeated), which OpenAPI
//     forbids: parameter (name, in) pairs must be unique per operation.
//  2. components.schemas.SceneCardResponse.background uses a "oneOf" between
//     the MediaResponse schema (which has no "type" and therefore accepts
//     anything) and an explicit null-only object. Code generators cannot infer
//     a discriminator for such a union; a plain nullable free-form field is
//     semantically identical.
//  3. Several schemas define both "id" and "_id" properties. Both map to the
//     Go field name "ID"; we add the ogen "x-ogen-properties" extension to
//     rename the generated field for "_id" to "NumericID".
//  4. Some properties use the non-standard `"format": "nullable"` instead of
//     `"nullable": true`. Generators treat the field as required, so a null
//     value fails to decode. The format is rewritten as the nullable keyword.
//  5. `SceneResource.links` is declared as an object but the API returns an
//     array (often `[]`). The field is unused by this client, so it is made
//     free-form to accept either shape.
//  6. `SiteResource.network` and `parent` reference `SiteResource` but the API
//     returns `null` for them. They are unused here, so they are made
//     free-form to accept an object or null.
//
// Usage:
//
//	go run ./scripts/fixporndbspec <input.json> <output.json>
package main

import (
	"encoding/json"
	"fmt"
	"os"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintf(os.Stderr, "usage: %s <input.json> <output.json>\n", os.Args[0])
		os.Exit(2)
	}
	in, out := os.Args[1], os.Args[2]

	raw, err := os.ReadFile(in)
	must(err)

	var doc map[string]any
	must(json.Unmarshal(raw, &doc))

	fixDuplicateAgeOperation(doc)
	fixSceneCardBackground(doc)
	fixIDPropertyCollisions(doc)
	fixNullableFormat(doc)
	fixSceneResourceLinks(doc)
	fixSiteResourceSelfReferences(doc)

	buf, err := json.MarshalIndent(doc, "", "  ")
	must(err)
	buf = append(buf, '\n')
	must(os.WriteFile(out, buf, 0o644))
	fmt.Printf("wrote %s\n", out)
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

// fixDuplicateAgeOperation removes a repeated PerformerSearchRequestAgeOperation
// parameter reference in the GET /performers operation.
func fixDuplicateAgeOperation(doc map[string]any) {
	paths, _ := doc["paths"].(map[string]any)
	performers, _ := paths["/performers"].(map[string]any)
	get, _ := performers["get"].(map[string]any)
	if get == nil {
		return
	}
	params, _ := get["parameters"].([]any)
	if len(params) == 0 {
		return
	}
	const ageOpRef = "#/components/parameters/PerformerSearchRequestAgeOperation"
	seen := false
	kept := params[:0]
	for _, p := range params {
		if m, ok := p.(map[string]any); ok {
			if ref, _ := m["$ref"].(string); ref == ageOpRef {
				if seen {
					continue // drop the duplicate
				}
				seen = true
			}
		}
		kept = append(kept, p)
	}
	get["parameters"] = kept
}

// fixSceneCardBackground rewrites the oneOf-with-null union in
// SceneCardResponse.background as a plain nullable free-form field.
func fixSceneCardBackground(doc map[string]any) {
	schemas := componentSchemas(doc)
	sceneCard, _ := schemas["SceneCardResponse"].(map[string]any)
	if sceneCard == nil {
		return
	}
	props, _ := sceneCard["properties"].(map[string]any)
	if props == nil {
		return
	}
	props["background"] = map[string]any{"nullable": true}
}

// fixIDPropertyCollisions adds x-ogen-properties so that schemas containing
// both "id" and "_id" properties generate distinct Go fields.
func fixIDPropertyCollisions(doc map[string]any) {
	schemas := componentSchemas(doc)
	for _, name := range []string{"SceneResource", "PerformerResource", "PerformerSiteResource"} {
		s, _ := schemas[name].(map[string]any)
		if s == nil {
			continue
		}
		props, _ := s["properties"].(map[string]any)
		if props == nil {
			continue
		}
		if _, ok := props["_id"]; !ok {
			continue
		}
		if _, ok := props["id"]; !ok {
			continue
		}
		xprops, _ := s["x-ogen-properties"].(map[string]any)
		if xprops == nil {
			xprops = map[string]any{}
		}
		xprops["_id"] = map[string]any{"name": "NumericID"}
		s["x-ogen-properties"] = xprops
	}
}

func componentSchemas(doc map[string]any) map[string]any {
	components, _ := doc["components"].(map[string]any)
	schemas, _ := components["schemas"].(map[string]any)
	if schemas == nil {
		return map[string]any{}
	}

	return schemas
}

// fixNullableFormat rewrites the non-standard `"format": "nullable"` marker
// to the OpenAPI `"nullable": true` keyword, recursively across the document.
func fixNullableFormat(doc map[string]any) {
	walkMaps(doc, func(m map[string]any) {
		if m["format"] != "nullable" {
			return
		}
		delete(m, "format")
		m["nullable"] = true
	})
}

// walkMaps calls fn for every object in a decoded JSON value.
func walkMaps(v any, fn func(map[string]any)) {
	switch v := v.(type) {
	case map[string]any:
		fn(v)
		for _, child := range v {
			walkMaps(child, fn)
		}
	case []any:
		for _, child := range v {
			walkMaps(child, fn)
		}
	}
}

// fixSceneResourceLinks makes SceneResource.links free-form: the spec says it
// is an object, but the API returns an array.
func fixSceneResourceLinks(doc map[string]any) {
	makeFreeForm(doc, "SceneResource", "links")
}

// fixSiteResourceSelfReferences makes SiteResource.network and parent
// free-form: they reference SiteResource but the API returns null.
func fixSiteResourceSelfReferences(doc map[string]any) {
	makeFreeForm(doc, "SiteResource", "network", "parent")
}

// makeFreeForm replaces the named properties of a schema with an unconstrained
// nullable value, which ogen decodes as jx.Raw.
func makeFreeForm(doc map[string]any, schemaName string, properties ...string) {
	schema, _ := componentSchemas(doc)[schemaName].(map[string]any)
	if schema == nil {
		return
	}
	props, _ := schema["properties"].(map[string]any)
	if props == nil {
		return
	}
	for _, name := range properties {
		props[name] = map[string]any{"nullable": true}
	}
}
