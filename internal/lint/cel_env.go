package lint

import (
	"encoding/json"

	catalog_pb "github.com/dnswlt/swcat/internal/catalog/pb"
	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/common/types"
	celref "github.com/google/cel-go/common/types/ref"
	"github.com/google/cel-go/ext"
)

// newCELEnv returns the environment lint rules are compiled in.
//
// Besides the entity variables, it declares json.decode and json.valid, so that
// rules can check annotations whose values are JSON documents. cel-go ships
// json.encode but no decoder: CEL expects the host to pass structured data, and
// annotations are strings that only their consumers know to be JSON.
// cel.bind and optional field access (e.?port) keep rules over decoded values
// readable.
func newCELEnv() (*cel.Env, error) {
	return cel.NewEnv(
		cel.Types(&catalog_pb.Entity{}),
		cel.Variable("kind", cel.StringType),
		cel.Variable("metadata", cel.ObjectType("swcat.catalog.v1.Metadata")),
		// spec is dyn so that it can hold any of the *Spec messages.
		cel.Variable("spec", cel.DynType),
		ext.Bindings(),
		cel.OptionalTypes(),
		cel.Function("json.decode",
			cel.Overload("json_decode_string", []*cel.Type{cel.StringType}, cel.DynType,
				cel.UnaryBinding(jsonDecode))),
		cel.Function("json.valid",
			cel.Overload("json_valid_string", []*cel.Type{cel.StringType}, cel.BoolType,
				cel.UnaryBinding(jsonValid))),
	)
}

// jsonDecode parses a JSON document into CEL values: objects become
// map(string, dyn), arrays lists, and all numbers doubles, as in JSON.
func jsonDecode(arg celref.Val) celref.Val {
	s, ok := arg.(types.String)
	if !ok {
		return types.MaybeNoSuchOverloadErr(arg)
	}
	v, err := parseJSON(s)
	if err != nil {
		return types.NewErr("json.decode: invalid JSON: %v", err)
	}
	return types.DefaultTypeAdapter.NativeToValue(v)
}

// jsonValid reports whether json.decode would succeed. Rules guard with it
// (json.valid(v) && json.decode(v)...), because a check that fails with an
// error reports the error text rather than the rule's message alone.
func jsonValid(arg celref.Val) celref.Val {
	s, ok := arg.(types.String)
	if !ok {
		return types.MaybeNoSuchOverloadErr(arg)
	}
	_, err := parseJSON(s)
	return types.Bool(err == nil)
}

// parseJSON backs both functions so that they agree: json.Valid accepts
// documents that json.Unmarshal rejects, such as numbers beyond float64.
func parseJSON(s types.String) (any, error) {
	var v any
	err := json.Unmarshal([]byte(s), &v)
	return v, err
}
