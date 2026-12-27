// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	_ "embed" // for the document below
	"net/http"
	"regexp"

	"github.com/Serraniel/nepfleet/schemas"
)

//go:embed openapi.yaml
var openAPISpec []byte

func serveOpenAPI(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/yaml")
	_, _ = w.Write(openAPISpec)
}

var schemaName = regexp.MustCompile(`^(fleet|stack|host|template)\.schema\.json$`)

// serveSchema answers the JSON Schema of this release's fleet.yaml,
// stack.yaml, hosts/*.yaml or template.yaml, for editors.
func serveSchema(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("file")
	if !schemaName.MatchString(name) {
		http.NotFound(w, r)
		return
	}
	b, err := schemas.FS.ReadFile(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/schema+json")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(b)
}
