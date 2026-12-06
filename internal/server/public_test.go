package server

import (
	"strings"
	"testing"
)

// Every endpoint is in the OpenAPI document, with its method and the
// scope it needs.
func TestOpenAPICoversRoutes(t *testing.T) {
	doc := string(openAPI)
	for _, rt := range (&Public{}).routes() {
		method, path, _ := strings.Cut(rt.pattern, " ")
		start := strings.Index(doc, "\n  "+path+":\n")
		if start < 0 {
			t.Errorf("%s isn't in openapi.yaml", path)
			continue
		}
		// The path's block runs to the next path or the components.
		block := doc[start+1:]
		if end := strings.Index(block[1:], "\n  /"); end >= 0 {
			block = block[:end+1]
		}
		if end := strings.Index(block, "\ncomponents:"); end >= 0 {
			block = block[:end]
		}
		if !strings.Contains(block, "\n    "+strings.ToLower(method)+":\n") {
			t.Errorf("%s has no %s in openapi.yaml", path, method)
		}
		if !strings.Contains(block, "`"+rt.scope+"`") {
			t.Errorf("%s %s doesn't say it needs %s", method, path, rt.scope)
		}
	}
}
