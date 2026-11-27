package graphql

import (
	"encoding/json"

	"github.com/vektah/gqlparser/v2/ast"
)

// ArgSchema maps the GraphQL type t of one field argument to the JSON Schema
// the model sees for that tool parameter, with a node budget of its own.
// Tests only: a tool builder uses one newArgMapper per tool, so the budget
// is shared by all of its arguments.
func ArgSchema(s *ast.Schema, def *ast.Value, t *ast.Type) (schema json.RawMessage, required, degraded bool) {
	return newArgMapper(s).arg(def, t)
}
