package main

import (
	"encoding/json"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// decodeSpec parses a JSON spec fixture into the generic document shape the
// fixer operates on.
func decodeSpec(raw string) map[string]any {
	var doc map[string]any
	ExpectWithOffset(1, json.Unmarshal([]byte(raw), &doc)).To(Succeed())

	return doc
}

// schemaProps returns the properties of a named component schema.
func schemaProps(doc map[string]any, schema string) map[string]any {
	components, ok := doc["components"].(map[string]any)
	ExpectWithOffset(1, ok).To(BeTrue(), "components missing")
	schemas, ok := components["schemas"].(map[string]any)
	ExpectWithOffset(1, ok).To(BeTrue(), "schemas missing")
	s, ok := schemas[schema].(map[string]any)
	ExpectWithOffset(1, ok).To(BeTrue(), "schema %s missing", schema)
	props, ok := s["properties"].(map[string]any)
	ExpectWithOffset(1, ok).To(BeTrue(), "%s.properties missing", schema)

	return props
}

var _ = Describe("fixporndbspec", func() {
	Describe("duplicate age_operation", func() {
		It("keeps one reference and removes the rest", func() {
			doc := decodeSpec(`{
				"paths": {"/performers": {"get": {"parameters": [
					{"$ref": "#/components/parameters/PerformerSearchRequestAgeOperation"},
					{"name": "page", "in": "query"},
					{"$ref": "#/components/parameters/PerformerSearchRequestAgeOperation"}
				]}}}
			}`)

			applied, err := fixDuplicateAgeOperation(doc)
			Expect(err).NotTo(HaveOccurred())
			Expect(applied).To(BeTrue())

			params := doc["paths"].(map[string]any)["/performers"].(map[string]any)["get"].(map[string]any)["parameters"].([]any)
			Expect(params).To(HaveLen(2))
			Expect(countAgeOperationRefs(params)).To(Equal(1))
		})

		It("is a no-op when the parameter is unique", func() {
			doc := decodeSpec(`{
				"paths": {"/performers": {"get": {"parameters": [
					{"$ref": "#/components/parameters/PerformerSearchRequestAgeOperation"}
				]}}}
			}`)

			applied, err := fixDuplicateAgeOperation(doc)
			Expect(err).NotTo(HaveOccurred())
			Expect(applied).To(BeFalse())
		})

		It("fails when parameters is not an array", func() {
			doc := decodeSpec(`{"paths": {"/performers": {"get": {"parameters": {}}}}}`)

			_, err := fixDuplicateAgeOperation(doc)
			Expect(err).To(HaveOccurred())
		})
	})

	Describe("SceneCardResponse.background", func() {
		It("replaces the oneOf union with a nullable field", func() {
			doc := decodeSpec(`{
				"components": {"schemas": {"SceneCardResponse": {"properties": {
					"background": {"oneOf": [{"$ref": "#/components/schemas/MediaResponse"}, {"type": "object"}]}
				}}}}
			}`)

			applied, err := fixSceneCardBackground(doc)
			Expect(err).NotTo(HaveOccurred())
			Expect(applied).To(BeTrue())

			bg := schemaProps(doc, "SceneCardResponse")["background"].(map[string]any)
			Expect(bg).To(Equal(map[string]any{"nullable": true}))
		})

		It("is a no-op when there is no oneOf", func() {
			doc := decodeSpec(`{
				"components": {"schemas": {"SceneCardResponse": {"properties": {
					"background": {"type": "string"}
				}}}}
			}`)

			applied, err := fixSceneCardBackground(doc)
			Expect(err).NotTo(HaveOccurred())
			Expect(applied).To(BeFalse())
		})
	})

	Describe("id/_id collisions", func() {
		It("renames _id in every schema, not just known ones", func() {
			doc := decodeSpec(`{
				"components": {"schemas": {
					"SceneResource": {"properties": {"id": {"type": "string"}, "_id": {"type": "number"}}},
					"SomeFutureSchema": {"properties": {"id": {"type": "string"}, "_id": {"type": "number"}}},
					"Untouched": {"properties": {"id": {"type": "string"}}}
				}}
			}`)

			applied, err := fixIDPropertyCollisions(doc)
			Expect(err).NotTo(HaveOccurred())
			Expect(applied).To(BeTrue())

			for _, name := range []string{"SceneResource", "SomeFutureSchema"} {
				s := doc["components"].(map[string]any)["schemas"].(map[string]any)[name].(map[string]any)
				xprops := s["x-ogen-properties"].(map[string]any)
				Expect(xprops["_id"]).To(Equal(map[string]any{"name": numericIDName}))
			}

			untouched := doc["components"].(map[string]any)["schemas"].(map[string]any)["Untouched"]
			Expect(untouched).NotTo(HaveKey("x-ogen-properties"))
		})

		It("is idempotent", func() {
			doc := decodeSpec(`{
				"components": {"schemas": {
					"SceneResource": {"properties": {"id": {"type": "string"}, "_id": {"type": "number"}}}
				}}
			}`)

			first, err := fixIDPropertyCollisions(doc)
			Expect(err).NotTo(HaveOccurred())
			Expect(first).To(BeTrue())

			second, err := fixIDPropertyCollisions(doc)
			Expect(err).NotTo(HaveOccurred())
			Expect(second).To(BeTrue(), "the fixer reapplies the same rename")

			s := doc["components"].(map[string]any)["schemas"].(map[string]any)["SceneResource"].(map[string]any)
			Expect(s["x-ogen-properties"]).To(HaveLen(1))
		})
	})

	Describe("nullable format", func() {
		It("rewrites nested format markers", func() {
			doc := decodeSpec(`{
				"components": {"schemas": {"X": {"properties": {
					"a": {"type": "string", "format": "nullable"},
					"b": {"type": "array", "items": {"type": "string", "format": "nullable"}}
				}}}}
			}`)

			applied, err := fixNullableFormat(doc)
			Expect(err).NotTo(HaveOccurred())
			Expect(applied).To(BeTrue())

			props := schemaProps(doc, "X")
			a := props["a"].(map[string]any)
			Expect(a).NotTo(HaveKey("format"))
			Expect(a["nullable"]).To(BeTrue())
			b := props["b"].(map[string]any)["items"].(map[string]any)
			Expect(b).NotTo(HaveKey("format"))
			Expect(b["nullable"]).To(BeTrue())
		})

		It("is a no-op when no nullable formats exist", func() {
			doc := decodeSpec(`{"components": {"schemas": {"X": {"properties": {"a": {"type": "string"}}}}}}`)

			applied, err := fixNullableFormat(doc)
			Expect(err).NotTo(HaveOccurred())
			Expect(applied).To(BeFalse())
		})
	})

	Describe("free-form properties", func() {
		It("makes SceneResource.links free-form", func() {
			doc := decodeSpec(`{
				"components": {"schemas": {"SceneResource": {"properties": {
					"links": {"type": "object"},
					"title": {"type": "string"}
				}}}}
			}`)

			applied, err := fixSceneResourceLinks(doc)
			Expect(err).NotTo(HaveOccurred())
			Expect(applied).To(BeTrue())
			Expect(schemaProps(doc, "SceneResource")["links"]).To(Equal(map[string]any{"nullable": true}))
			Expect(schemaProps(doc, "SceneResource")["title"]).To(Equal(map[string]any{"type": "string"}))
		})

		It("makes SiteResource.network and parent free-form", func() {
			doc := decodeSpec(`{
				"components": {"schemas": {"SiteResource": {"properties": {
					"network": {"$ref": "#/components/schemas/SiteResource"},
					"parent": {"$ref": "#/components/schemas/SiteResource"},
					"name": {"type": "string"}
				}}}}
			}`)

			applied, err := fixSiteResourceSelfReferences(doc)
			Expect(err).NotTo(HaveOccurred())
			Expect(applied).To(BeTrue())

			props := schemaProps(doc, "SiteResource")
			Expect(props["network"]).To(Equal(map[string]any{"nullable": true}))
			Expect(props["parent"]).To(Equal(map[string]any{"nullable": true}))
			Expect(props["name"]).To(Equal(map[string]any{"type": "string"}))
		})
	})

	Describe("deepObject parameter maps", func() {
		It("gives empty object deepObject parameters string-map values", func() {
			doc := decodeSpec(`{
				"components": {"parameters": {
					"Performers": {"style": "deepObject", "schema": {"type": "object", "description": "performers"}},
					"Tags": {"style": "deepObject", "schema": {"type": "object", "additionalProperties": {"type": "string"}}},
					"Page": {"in": "query", "schema": {"type": "integer"}}
				}}
			}`)

			applied, err := fixDeepObjectParameters(doc)
			Expect(err).NotTo(HaveOccurred())
			Expect(applied).To(BeTrue())

			params := doc["components"].(map[string]any)["parameters"].(map[string]any)
			performers := params["Performers"].(map[string]any)["schema"].(map[string]any)
			Expect(performers["additionalProperties"]).To(Equal(map[string]any{"type": "string"}))
			tags := params["Tags"].(map[string]any)["schema"].(map[string]any)
			Expect(tags["additionalProperties"]).To(Equal(map[string]any{"type": "string"}))
			page := params["Page"].(map[string]any)["schema"].(map[string]any)
			Expect(page).NotTo(HaveKey("additionalProperties"))

			applied, err = fixDeepObjectParameters(doc)
			Expect(err).NotTo(HaveOccurred())
			Expect(applied).To(BeFalse())
		})

		It("is a no-op when there are no parameters", func() {
			applied, err := fixDeepObjectParameters(decodeSpec(`{}`))
			Expect(err).NotTo(HaveOccurred())
			Expect(applied).To(BeFalse())
		})
	})

	Describe("PerformerResource.parent", func() {
		It("adds a canonical performer reference and is idempotent", func() {
			doc := decodeSpec(`{"components":{"schemas":{"PerformerResource":{"properties":{"name":{"type":"string"}}}}}}`)

			applied, err := fixPerformerResourceParent(doc)
			Expect(err).NotTo(HaveOccurred())
			Expect(applied).To(BeTrue())
			Expect(schemaProps(doc, "PerformerResource")["parent"]).To(Equal(map[string]any{
				"$ref": "#/components/schemas/PerformerParentResource",
			}))

			applied, err = fixPerformerResourceParent(doc)
			Expect(err).NotTo(HaveOccurred())
			Expect(applied).To(BeFalse())
		})
	})

	Describe("SceneResource.url", func() {
		It("marks url as nullable", func() {
			doc := decodeSpec(`{
				"components": {"schemas": {"SceneResource": {"properties": {
					"url": {"type": "string"},
					"title": {"type": "string"}
				}}}}
			}`)

			applied, err := fixSceneResourceURLNullable(doc)
			Expect(err).NotTo(HaveOccurred())
			Expect(applied).To(BeTrue())

			props := schemaProps(doc, "SceneResource")
			Expect(props["url"]).To(Equal(map[string]any{"type": "string", "nullable": true}))
			Expect(props["title"]).To(Equal(map[string]any{"type": "string"}))
		})

		It("is a no-op when url is already nullable", func() {
			doc := decodeSpec(`{
				"components": {"schemas": {"SceneResource": {"properties": {
					"url": {"type": "string", "nullable": true}
				}}}}
			}`)

			applied, err := fixSceneResourceURLNullable(doc)
			Expect(err).NotTo(HaveOccurred())
			Expect(applied).To(BeFalse())
		})
	})

	Describe("applyFixers", func() {
		It("repairs a document containing every defect and is idempotent", func() {
			doc := decodeSpec(`{
				"paths": {"/performers": {"get": {"parameters": [
					{"$ref": "#/components/parameters/PerformerSearchRequestAgeOperation"},
					{"$ref": "#/components/parameters/PerformerSearchRequestAgeOperation"}
				]}}},
				"components": {"schemas": {
					"SceneCardResponse": {"properties": {"background": {"oneOf": [{"type": "object"}]}}},
					"SceneResource": {"properties": {
						"id": {"type": "string"},
						"_id": {"type": "number"},
						"links": {"type": "object"},
						"date": {"type": "string", "format": "nullable"}
					}},
					"SiteResource": {"properties": {
						"network": {"$ref": "#/components/schemas/SiteResource"},
						"parent": {"$ref": "#/components/schemas/SiteResource"}
					}}
				}}
			}`)

			Expect(applyFixers(doc)).To(Succeed())

			Expect(schemaProps(doc, "SceneCardResponse")["background"]).To(Equal(map[string]any{"nullable": true}))
			Expect(schemaProps(doc, "SceneResource")["links"]).To(Equal(map[string]any{"nullable": true}))
			date := schemaProps(doc, "SceneResource")["date"].(map[string]any)
			Expect(date).NotTo(HaveKey("format"))
			Expect(date["nullable"]).To(BeTrue())
			Expect(schemaProps(doc, "SiteResource")["network"]).To(Equal(map[string]any{"nullable": true}))

			// All defects are gone, so a second pass must not report changes.
			Expect(applyFixers(doc)).To(Succeed())
		})
	})

	var _ = Describe("performer nullable properties", func() {
		It("marks non-nullable performer properties that the API can null as nullable", func() {
			doc := decodeSpec(`{
			"components": {"schemas": {
				"PerformerResource": {"properties": {"disambiguation": {"type": "string"}, "name": {"type": "string"}}},
				"PerformerSiteResource": {"properties": {"bio": {"type": "string"}}},
				"PerformerExtraDataObject": {"properties": {
					"gender": {"type": "string"},
					"fakeboobs": {"type": "boolean"},
					"birthday": {"type": "string"}
				}}
			}}
		}`)

			applied, err := fixPerformerNullables(doc)
			Expect(err).NotTo(HaveOccurred())
			Expect(applied).To(BeTrue())

			pr := schemaProps(doc, "PerformerResource")
			Expect(pr["disambiguation"].(map[string]any)["nullable"]).To(BeTrue())
			Expect(pr["name"].(map[string]any)).NotTo(HaveKey("nullable"), "non-listed properties untouched")

			Expect(schemaProps(doc, "PerformerSiteResource")["bio"].(map[string]any)["nullable"]).To(BeTrue())

			extra := schemaProps(doc, "PerformerExtraDataObject")
			Expect(extra["gender"].(map[string]any)["nullable"]).To(BeTrue())
			Expect(extra["fakeboobs"].(map[string]any)["nullable"]).To(BeTrue())
			Expect(extra["birthday"].(map[string]any)["nullable"]).To(BeTrue())
		})

		It("is a no-op when properties are already nullable", func() {
			doc := decodeSpec(`{"components":{"schemas":{"PerformerResource":{"properties":{"disambiguation":{"type":"string","nullable":true}}}}}}`)
			applied, err := fixPerformerNullables(doc)
			Expect(err).NotTo(HaveOccurred())
			Expect(applied).To(BeFalse())
		})
	})

})
