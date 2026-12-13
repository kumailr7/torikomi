package importer

import (
	"strconv"

	"github.com/zclconf/go-cty/cty"

	"tf-importium/internal/model"
)

func ctyString(s string) cty.Value { return cty.StringVal(s) }

func ctyScalar(sg model.Suggestion) (cty.Value, bool) {
	switch sg.Kind {
	case "string":
		return cty.StringVal(sg.Live), true
	case "bool":
		b, err := strconv.ParseBool(sg.Live)
		return cty.BoolVal(b), err == nil
	case "number":
		f, err := strconv.ParseFloat(sg.Live, 64)
		return cty.NumberFloatVal(f), err == nil
	}
	return cty.NilVal, false
}
