// Package errors deliberately collides with the generated errors import.
package errors

import (
	alt "example.com/structural/internal/supportvalues"
	"fmt"
)

func ParseName(value string) (string, error) {
	fmt.Println("parse:" + value)
	return "parsed:" + value, nil
}
func OpenResource() (string, error) { fmt.Println("provide:local"); return "local-resource", nil }
func Initialize() error             { fmt.Println("initialize:local"); return nil }
func DefaultLabel() string          { return "local-default" }

type Name string

func ParseTyped(value string) (Name, error) {
	fmt.Println("parse-typed:" + value)
	return Name("typed:" + value), nil
}

// Root is a subcommand `support` -- Same-package command infrastructure.
// Initializer: Initialize
// Flags:
//
//	name: (parser: ParseName) --name Name to convert.
//	resource: (generator: OpenResource) Local resource.
//	label: (default: errors.DefaultLabel()) --label Local default expression.
func Root(name, resource, label string) error {
	fmt.Printf("root:%s:%s:%s\n", name, resource, label)
	return nil
}

// Nested is a subcommand `support nested` -- Same-package nested infrastructure.
// Flags:
//
//	name: (parser: ParseName) @1 Name to convert.
//	resource: (generator: OpenResource) Local resource.
//	label: (default: errors.DefaultLabel()) --label Local default expression.
func Nested(name, resource, label string) error {
	fmt.Printf("nested:%s:%s:%s\n", name, resource, label)
	return nil
}

// Named is a subcommand `support named` -- Preserve action-package named types.
// Flags:
//
//	name: (parser: ParseTyped) @1 Named value.
func Named(name Name) error { fmt.Printf("named:%s\n", name); return nil }

// Remote is a subcommand `support remote` -- Separate-package infrastructure and aliases.
// Initializer: "example.com/structural/internal/supportvalues".Initialize
// Flags:
//
//	name: (parser: "example.com/structural/internal/supportvalues".ParseName) @1 Named value.
//	resource: (generator: "example.com/structural/internal/supportvalues".OpenResource) Remote resource.
//	label: (default: alt.DefaultLabel()) --label Remote default.
func Remote(name alt.Name, resource, label string) error {
	fmt.Printf("remote:%s:%s:%s\n", name, resource, label)
	return nil
}
