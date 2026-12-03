//go:build go1.24

// The go line in go.mod predates Go 1.24, so Go 1.24+ toolchains keep the
// old crypto/tls default for this binary (GODEBUG tlsmlkem=0) and never offer
// the X25519MLKEM768 hybrid post-quantum key exchange. Opt in explicitly.
// Operators can still turn it off at run time with GODEBUG=tlsmlkem=0.

//go:debug tlsmlkem=1

package main
