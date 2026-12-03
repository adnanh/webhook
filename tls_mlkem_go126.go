//go:build go1.26

// Same as tls_mlkem.go for the SecP256r1MLKEM768 and SecP384r1MLKEM1024
// hybrids that Go 1.26 added to the defaults (GODEBUG tlssecpmlkem).

//go:debug tlssecpmlkem=1

package main
