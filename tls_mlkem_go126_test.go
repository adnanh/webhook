//go:build go1.26

package main

import "crypto/tls"

func init() {
	tlsKeyExchangeTests = append(tlsKeyExchangeTests, tls.SecP256r1MLKEM768, tls.SecP384r1MLKEM1024)
}
