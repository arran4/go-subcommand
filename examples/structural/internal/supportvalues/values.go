// Package testing exercises import names that differ from the path base.
package testing

import "fmt"

type Name string

func ParseName(value string) (Name, error) {
	fmt.Println("parse-remote:" + value)
	return Name("remote:" + value), nil
}
func OpenResource() (string, error) { fmt.Println("provide:remote"); return "remote-resource", nil }
func Initialize() error             { fmt.Println("initialize:remote"); return nil }
func DefaultLabel() string          { return "remote-default" }
