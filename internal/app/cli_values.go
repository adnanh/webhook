package app

import "strings"

type stringValues []string

func (v *stringValues) String() string     { return strings.Join(*v, ",") }
func (v *stringValues) Set(s string) error { *v = append(*v, s); return nil }
