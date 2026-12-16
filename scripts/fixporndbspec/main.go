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
//  7. The deepObject query parameters `performers` and `tags` are declared as
//     empty objects. ogen generates decoding code that `go vet` reports as
//     unreachable; declaring them as string-valued maps matches the examples
//     and produces ordinary map code.
//  8. Several non-required performer properties are declared non-nullable but
//     the API returns `null` for them. Notably `PerformerResource.disambiguation`
//     (which breaks decoding `GET /performers/{identifier}`),
//     `PerformerSiteResource.bio`, and the `PerformerExtraDataObject`
//     properties. They are marked `nullable`.
//  9. `SceneResource.description` is declared non-nullable but the API returns
//     `null` for scenes without a description, which breaks decoding
//     `GET /scenes`. It is marked `nullable`.
//  10. `SceneResource.url` is declared non-nullable but the API returns `null`
//     for scenes without a canonical source URL, which breaks decoding
//     `GET /scenes`. It is marked `nullable`.
//  11. `PerformerResource.extras.links` is declared as a nullable string map but
//     the API returns `[]` for performers without links, which breaks decoding
//     `GET /performers/{identifier}`. The field is unused here, so it is made
//     free-form to accept an object, array, or null.
//  12. `PerformerResource.parent` is added for per-site performers, which embed
//     the canonical performer used to distinguish legitimate numeric names
//     from numeric per-site disambiguation suffixes.
//
// The fixer fails if it detects one of these defects but cannot repair it,
// rather than silently leaving a broken spec behind.
//
// Usage:
//
//	go run ./scripts/fixporndbspec <input.json> <output.json>
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
)

const (
	ageOperationRef = "#/components/parameters/PerformerSearchRequestAgeOperation"
	numericIDName   = "NumericID"
)

type fixer struct {
	name  string
	apply func(map[string]any) (bool, error)
}

var fixers = []fixer{
	{name: "duplicate age_operation", apply: fixDuplicateAgeOperation},
	{name: "SceneCardResponse.background", apply: fixSceneCardBackground},
	{name: "id/_id property collisions", apply: fixIDPropertyCollisions},
	{name: "nullable format", apply: fixNullableFormat},
	{name: "SceneResource.links", apply: fixSceneResourceLinks},
	{name: "SiteResource self-references", apply: fixSiteResourceSelfReferences},
	{name: "deepObject parameter maps", apply: fixDeepObjectParameters},
	{name: "performer nullable properties", apply: fixPerformerNullables},
	{name: "SceneResource.description nullable", apply: fixSceneResourceDescriptionNullable},
	{name: "SceneResource.url nullable", apply: fixSceneResourceURLNullable},
	{name: "PerformerResource.extras.links free-form", apply: fixPerformerResourceExtrasLinks},
	{name: "PerformerResource.parent", apply: fixPerformerResourceParent},
}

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

	must(applyFixers(doc))

	buf, err := json.MarshalIndent(doc, "", "  ")
	must(err)
	buf = append(buf, '\n')
	must(os.WriteFile(out, buf, 0o644))
	fmt.Printf("wrote %s\n", out)
}

func applyFixers(doc map[string]any) error {
	for _, f := range fixers {
		applied, err := f.apply(doc)
		if err != nil {
			return fmt.Errorf("%s: %w", f.name, err)
		}
		if applied {
			fmt.Printf("fixed %s\n", f.name)
		}
	}

	return nil
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

// fixDuplicateAgeOperation removes any repeated
// PerformerSearchRequestAgeOperation parameter reference in the GET
// /performers operation.
func fixDuplicateAgeOperation(doc map[string]any) (bool, error) {
	get, ok := operationObject(doc, "/performers", "get")
	if !ok {
		return false, nil
	}
	rawParams, ok := get["parameters"]
	if !ok {
		return false, nil
	}
	params, ok := rawParams.([]any)
	if !ok {
		return false, fmt.Errorf("parameters is %T, want array", rawParams)
	}

	kept, applied := dedupeAgeOperation(params)
	if applied {
		get["parameters"] = kept
	}
	if countAgeOperationRefs(kept) > 1 {
		return applied, errors.New("failed to remove duplicate age_operation parameter")
	}

	return applied, nil
}

// operationObject walks doc.paths[path][method] and reports whether it is an
// object.
func operationObject(doc map[string]any, path, method string) (map[string]any, bool) {
	paths, ok := doc["paths"].(map[string]any)
	if !ok {
		return nil, false
	}
	item, ok := paths[path].(map[string]any)
	if !ok {
		return nil, false
	}
	op, ok := item[method].(map[string]any)

	return op, ok
}

// dedupeAgeOperation keeps the first age_operation reference and drops the
// rest.
func dedupeAgeOperation(params []any) ([]any, bool) {
	seen := false
	applied := false
	kept := make([]any, 0, len(params))
	for _, p := range params {
		if isAgeOperationRef(p) {
			if seen {
				applied = true

				continue
			}
			seen = true
		}
		kept = append(kept, p)
	}

	return kept, applied
}

func isAgeOperationRef(p any) bool {
	m, ok := p.(map[string]any)
	if !ok {
		return false
	}
	ref, _ := m["$ref"].(string)

	return ref == ageOperationRef
}

func countAgeOperationRefs(params []any) int {
	n := 0
	for _, p := range params {
		if isAgeOperationRef(p) {
			n++
		}
	}

	return n
}

// fixSceneCardBackground rewrites the oneOf-with-null union in
// SceneCardResponse.background as a plain nullable free-form field.
func fixSceneCardBackground(doc map[string]any) (bool, error) {
	schemas := componentSchemas(doc)
	sceneCard, ok := schemas["SceneCardResponse"].(map[string]any)
	if !ok {
		return false, nil
	}
	rawProps, ok := sceneCard["properties"]
	if !ok {
		return false, nil
	}
	props, ok := rawProps.(map[string]any)
	if !ok {
		return false, fmt.Errorf("properties is %T, want object", rawProps)
	}
	rawBackground, ok := props["background"]
	if !ok {
		return false, nil
	}
	background, ok := rawBackground.(map[string]any)
	if !ok {
		return false, fmt.Errorf("background is %T, want object", rawBackground)
	}
	if _, ok := background["oneOf"]; !ok {
		return false, nil
	}

	props["background"] = map[string]any{"nullable": true}
	fixed, _ := props["background"].(map[string]any)
	if _, still := fixed["oneOf"]; still {
		return true, errors.New("failed to replace background oneOf")
	}

	return true, nil
}

// fixIDPropertyCollisions adds x-ogen-properties so that schemas containing
// both "id" and "_id" properties generate distinct Go fields.
func fixIDPropertyCollisions(doc map[string]any) (bool, error) {
	applied := false
	for name, rawSchema := range componentSchemas(doc) {
		schema, ok := rawSchema.(map[string]any)
		if !ok {
			continue
		}
		changed, err := fixSchemaIDCollision(name, schema)
		applied = applied || changed
		if err != nil {
			return applied, err
		}
	}

	return applied, nil
}

// fixSchemaIDCollision renames the "_id" property of a single schema when it
// also has an "id" property.
func fixSchemaIDCollision(name string, schema map[string]any) (bool, error) {
	rawProps, ok := schema["properties"]
	if !ok {
		return false, nil
	}
	props, ok := rawProps.(map[string]any)
	if !ok {
		return false, fmt.Errorf("%s.properties is %T, want object", name, rawProps)
	}
	if _, ok := props["id"]; !ok {
		return false, nil
	}
	if _, ok := props["_id"]; !ok {
		return false, nil
	}

	xprops := map[string]any{}
	if rawXProps, ok := schema["x-ogen-properties"]; ok {
		xprops, ok = rawXProps.(map[string]any)
		if !ok {
			return false, fmt.Errorf("%s.x-ogen-properties is %T, want object", name, rawXProps)
		}
	}
	xprops["_id"] = map[string]any{"name": numericIDName}
	schema["x-ogen-properties"] = xprops

	got, _ := xprops["_id"].(map[string]any)
	if got["name"] != numericIDName {
		return true, fmt.Errorf("%s: failed to rename _id", name)
	}

	return true, nil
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
func fixNullableFormat(doc map[string]any) (bool, error) {
	applied := false
	walkMaps(doc, func(m map[string]any) {
		if m["format"] != "nullable" {
			return
		}
		delete(m, "format")
		m["nullable"] = true
		applied = true
	})

	return applied, nil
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
func fixSceneResourceLinks(doc map[string]any) (bool, error) {
	return makeFreeForm(doc, "SceneResource", "links")
}

// fixSiteResourceSelfReferences makes SiteResource.network and parent
// free-form: they reference SiteResource but the API returns null.
func fixSiteResourceSelfReferences(doc map[string]any) (bool, error) {
	return makeFreeForm(doc, "SiteResource", "network", "parent")
}

// fixDeepObjectParameters gives empty object deepObject query parameters a
// concrete string-map shape. ogen otherwise emits a fieldless struct whose URI
// decoder contains unreachable code, and the examples show string values.
func fixDeepObjectParameters(doc map[string]any) (bool, error) {
	components, _ := doc["components"].(map[string]any)
	params, _ := components["parameters"].(map[string]any)

	applied := false
	for name, rawParam := range params {
		param, ok := rawParam.(map[string]any)
		if !ok || param["style"] != "deepObject" {
			continue
		}
		schema, ok := param["schema"].(map[string]any)
		if !ok || schema["type"] != "object" {
			continue
		}
		if _, hasProperties := schema["properties"]; hasProperties {
			continue
		}
		if _, hasAdditional := schema["additionalProperties"]; hasAdditional {
			continue
		}

		schema["additionalProperties"] = map[string]any{"type": "string"}
		if _, ok := schema["additionalProperties"]; !ok {
			return applied, fmt.Errorf("%s: failed to add additionalProperties", name)
		}
		applied = true
	}

	return applied, nil
}

// makeFreeForm replaces the named properties of a schema with an unconstrained
// nullable value, which ogen decodes as jx.Raw.
func makeFreeForm(doc map[string]any, schemaName string, properties ...string) (bool, error) {
	rawSchema, ok := componentSchemas(doc)[schemaName]
	if !ok {
		return false, nil
	}
	schema, ok := rawSchema.(map[string]any)
	if !ok {
		return false, fmt.Errorf("%s is %T, want object", schemaName, rawSchema)
	}
	rawProps, ok := schema["properties"]
	if !ok {
		return false, nil
	}
	props, ok := rawProps.(map[string]any)
	if !ok {
		return false, fmt.Errorf("%s.properties is %T, want object", schemaName, rawProps)
	}

	applied := false
	for _, name := range properties {
		if _, ok := props[name]; !ok {
			continue
		}
		props[name] = map[string]any{"nullable": true}
		applied = true
	}

	return applied, nil
}

// fixSceneResourceDescriptionNullable marks SceneResource.description as
// nullable: the API returns `null` for scenes without a description, which
// would otherwise break generated decoders.
func fixSceneResourceDescriptionNullable(doc map[string]any) (bool, error) {
	sceneResource, ok := componentSchemas(doc)["SceneResource"].(map[string]any)
	if !ok {
		return false, nil
	}
	props, ok := sceneResource["properties"].(map[string]any)
	if !ok {
		return false, fmt.Errorf("SceneResource.properties is %T, want object", sceneResource["properties"])
	}
	rawProp, ok := props["description"].(map[string]any)
	if !ok {
		return false, nil
	}
	if rawProp["nullable"] == true {
		return false, nil
	}
	rawProp["nullable"] = true

	return true, nil
}

// fixSceneResourceURLNullable marks SceneResource.url as nullable: the API
// returns `null` for scenes without a canonical source URL, which would
// otherwise break generated decoders.
func fixSceneResourceURLNullable(doc map[string]any) (bool, error) {
	sceneResource, ok := componentSchemas(doc)["SceneResource"].(map[string]any)
	if !ok {
		return false, nil
	}
	props, ok := sceneResource["properties"].(map[string]any)
	if !ok {
		return false, fmt.Errorf("SceneResource.properties is %T, want object", sceneResource["properties"])
	}
	rawProp, ok := props["url"].(map[string]any)
	if !ok {
		return false, nil
	}
	if rawProp["nullable"] == true {
		return false, nil
	}
	rawProp["nullable"] = true

	return true, nil
}

// fixPerformerResourceParent exposes the canonical name embedded in a
// per-site performer response. PornDB uses it to qualify site-specific name
// suffixes without discarding legitimate numeric performer names.
func fixPerformerResourceParent(doc map[string]any) (bool, error) {
	schemas := componentSchemas(doc)
	perf, ok := schemas["PerformerResource"].(map[string]any)
	if !ok {
		return false, nil
	}
	props, ok := perf["properties"].(map[string]any)
	if !ok {
		return false, fmt.Errorf("PerformerResource.properties is %T, want object", perf["properties"])
	}
	if _, ok := props["parent"]; ok {
		return false, nil
	}
	props["parent"] = map[string]any{"$ref": "#/components/schemas/PerformerParentResource"}
	if _, ok := schemas["PerformerParentResource"]; !ok {
		schemas["PerformerParentResource"] = map[string]any{
			"type":       "object",
			"nullable":   true,
			"properties": map[string]any{"name": map[string]any{"type": "string"}},
		}
	}

	return true, nil
}

// fixPerformerResourceExtrasLinks makes PerformerResource.extras.links
// free-form: the spec says it is a nullable string map, but the API returns
// `[]` for performers without links. The field is unused by this client.
func fixPerformerResourceExtrasLinks(doc map[string]any) (bool, error) {
	perf, ok := componentSchemas(doc)["PerformerResource"].(map[string]any)
	if !ok {
		return false, nil
	}
	props, ok := perf["properties"].(map[string]any)
	if !ok {
		return false, fmt.Errorf("PerformerResource.properties is %T, want object", perf["properties"])
	}
	extras, ok := props["extras"].(map[string]any)
	if !ok {
		return false, nil
	}
	extrasProps, ok := extras["properties"].(map[string]any)
	if !ok {
		return false, fmt.Errorf("PerformerResource.extras.properties is %T, want object", extras["properties"])
	}
	if _, ok := extrasProps["links"]; !ok {
		return false, nil
	}
	extrasProps["links"] = map[string]any{"nullable": true}

	return true, nil
}

// performerNullableProps lists properties in performer schemas that are not
// marked nullable in the spec but for which the PornDB API returns `null`.
var performerNullableProps = map[string][]string{
	"PerformerResource":        {"disambiguation"},
	"PerformerSiteResource":    {"bio"},
	"PerformerExtraDataObject": perfExtraNullableProps,
}

// perfExtraNullableProps are `PerformerExtraDataObject` properties that the API
// can return as `null`.
var perfExtraNullableProps = []string{
	"astrology", "birthday", "birthplace", "birthplace_code", "cupsize",
	"ethnicity", "eye_colour", "fakeboobs", "gender", "haircolor", "height",
	"measurements", "nationality", "piercings", "tattoos", "weight",
}

// fixPerformerNullables marks performer properties that the API can return as
// `null` as nullable, so generated decoders accept them.
func fixPerformerNullables(doc map[string]any) (bool, error) {
	schemas := componentSchemas(doc)
	applied := false
	for schemaName, propNames := range performerNullableProps {
		rawSchema, ok := schemas[schemaName].(map[string]any)
		if !ok {
			continue
		}
		props, ok := rawSchema["properties"].(map[string]any)
		if !ok {
			return applied, fmt.Errorf("%s.properties is %T, want object", schemaName, rawSchema["properties"])
		}
		for _, propName := range propNames {
			rawProp, ok := props[propName].(map[string]any)
			if !ok {
				continue
			}
			if rawProp["nullable"] == true {
				continue
			}
			rawProp["nullable"] = true
			applied = true
		}
	}

	return applied, nil
}
