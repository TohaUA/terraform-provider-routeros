// Package diag has the diagnostics that resources return. It has the shape of the package of the same name in
// terraform-plugin-sdk, without the SDK.
package diag

import (
	"fmt"

	"github.com/hashicorp/go-cty/cty"
)

type Severity int

const (
	Error Severity = iota
	Warning
)

type Diagnostic struct {
	Severity      Severity
	Summary       string
	Detail        string
	AttributePath cty.Path
}

type Diagnostics []Diagnostic

func (diags Diagnostics) HasError() bool {
	for _, d := range diags {
		if d.Severity == Error {
			return true
		}
	}
	return false
}

func FromErr(err error) Diagnostics {
	if err == nil {
		return nil
	}
	return Diagnostics{{Severity: Error, Summary: err.Error()}}
}

func Errorf(format string, a ...any) Diagnostics {
	return Diagnostics{{Severity: Error, Summary: fmt.Sprintf(format, a...)}}
}
