package errors

type Name string

func ParseName(value string) (Name, error) { return Name(value), nil }
