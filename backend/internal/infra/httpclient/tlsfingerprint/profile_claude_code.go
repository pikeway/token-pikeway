package tlsfingerprint

import (
	utls "github.com/refraction-networking/utls" //nolint:revive // The package is named tls; the alias distinguishes it from crypto/tls.
)

// profile_claude_code.go constructs Claude Code native Bun ClientHello profiles
// for inference and OAuth control-plane traffic.
// The 2.1.334 profiles model Claude Code 2.1.321-2.1.334 (Bun 1.4.4-1.4.6,
// BoringSSL) with X25519MLKEM768 first in supported groups and key shares plus
// ed25519 and ecdsa_secp521r1_sha512 in signature_algorithms. The 2.1.351
// profiles model Claude Code 2.1.351 (Bun 1.5.0, BoringSSL), which prepends
// ML-DSA-65, ML-DSA-87, and ML-DSA-44 (0x0905, 0x0906, 0x0904) to that
// signature_algorithms list. Both planes advertise X25519MLKEM768, X25519,
// P-256, and P-384 groups with key shares for X25519MLKEM768 and X25519.
//
// Profiles return fresh slices on every call and integrate with the package's
// Dialer, HTTPProxyDialer, and SOCKS5ProxyDialer constructors. Neither plane
// negotiates HTTP/2: inference advertises ALPN http/1.1 only, and OAuth omits
// the ALPN extension entirely. Extension lists omit BoringSSL padding (21) and
// pre_shared_key (41) because the hybrid key share puts fresh ClientHellos past
// BoringSSL's 256-511 byte padding window and local Profile dialing does not
// attach pre-shared keys to these profiles.

const (
	// ClaudeCodeTLSProfile21334Name identifies the 2.1.334 inference ClientHello profile.
	ClaudeCodeTLSProfile21334Name = "claude-code-2.1.334-inference"
	// ClaudeOAuthTLSProfile21334Name identifies the 2.1.334 OAuth control-plane ClientHello profile.
	ClaudeOAuthTLSProfile21334Name = "claude-code-2.1.334-oauth"
	// ClaudeCodeTLSProfile21351Name identifies the 2.1.351 inference ClientHello profile.
	ClaudeCodeTLSProfile21351Name = "claude-code-2.1.351-inference"
	// ClaudeOAuthTLSProfile21351Name identifies the 2.1.351 OAuth control-plane ClientHello profile.
	ClaudeOAuthTLSProfile21351Name = "claude-code-2.1.351-oauth"

	// ClaudeCodeSignatureMLDSA65 is the IANA ML-DSA-65 signature scheme codepoint.
	ClaudeCodeSignatureMLDSA65 uint16 = 0x0905
	// ClaudeCodeSignatureMLDSA87 is the IANA ML-DSA-87 signature scheme codepoint.
	ClaudeCodeSignatureMLDSA87 uint16 = 0x0906
	// ClaudeCodeSignatureMLDSA44 is the IANA ML-DSA-44 signature scheme codepoint.
	ClaudeCodeSignatureMLDSA44 uint16 = 0x0904
)

// ClaudeCodeTLSProfile21334 returns a fresh Claude Code 2.1.334 native inference
// ClientHello profile (Bun 1.4.4-1.4.6) with ALPN http/1.1 and no padding or PSK
// extensions.
func ClaudeCodeTLSProfile21334() *Profile {
	return &Profile{
		Name:                ClaudeCodeTLSProfile21334Name,
		CipherSuites:        claudeCodeInferenceCipherSuites(),
		Curves:              claudeCodeCurves(),
		PointFormats:        []uint16{0},
		EnableGREASE:        false,
		SignatureAlgorithms: claudeCodeBaseSignatureAlgorithms(),
		ALPNProtocols:       []string{"http/1.1"},
		SupportedVersions:   []uint16{utls.VersionTLS13, utls.VersionTLS12},
		KeyShareGroups:      claudeCodeKeyShareGroups(),
		PSKModes:            []uint16{uint16(utls.PskModeDHE)},
		Extensions: []uint16{
			0, 23, 65281, 10, 11, 35, 16, 5, 13, 18, 51, 45, 43,
		},
	}
}

// ClaudeOAuthTLSProfile21334 returns a fresh Claude Code 2.1.334 OAuth
// control-plane ClientHello profile with Node's default cipher order, no ALPN
// extension, and no padding or PSK extensions.
func ClaudeOAuthTLSProfile21334() *Profile {
	return &Profile{
		Name:                ClaudeOAuthTLSProfile21334Name,
		CipherSuites:        claudeCodeOAuthCipherSuites(),
		Curves:              claudeCodeCurves(),
		PointFormats:        []uint16{0},
		EnableGREASE:        false,
		SignatureAlgorithms: claudeCodeBaseSignatureAlgorithms(),
		ALPNProtocols:       []string{"http/1.1"},
		SupportedVersions:   []uint16{utls.VersionTLS13, utls.VersionTLS12},
		KeyShareGroups:      claudeCodeKeyShareGroups(),
		PSKModes:            []uint16{uint16(utls.PskModeDHE)},
		Extensions: []uint16{
			0, 23, 65281, 10, 11, 35, 13, 51, 45, 43,
		},
	}
}

// ClaudeCodeTLSProfile21351 returns a fresh Claude Code 2.1.351 native inference
// ClientHello profile (Bun 1.5.0, BoringSSL) with ML-DSA-65/87/44 prepended to
// signature_algorithms and ALPN http/1.1.
func ClaudeCodeTLSProfile21351() *Profile {
	return &Profile{
		Name:                ClaudeCodeTLSProfile21351Name,
		CipherSuites:        claudeCodeInferenceCipherSuites(),
		Curves:              claudeCodeCurves(),
		PointFormats:        []uint16{0},
		EnableGREASE:        false,
		SignatureAlgorithms: claudeCodeMLDSASignatureAlgorithms(),
		ALPNProtocols:       []string{"http/1.1"},
		SupportedVersions:   []uint16{utls.VersionTLS13, utls.VersionTLS12},
		KeyShareGroups:      claudeCodeKeyShareGroups(),
		PSKModes:            []uint16{uint16(utls.PskModeDHE)},
		Extensions: []uint16{
			0, 23, 65281, 10, 11, 35, 16, 5, 13, 18, 51, 45, 43,
		},
	}
}

// ClaudeOAuthTLSProfile21351 returns a fresh Claude Code 2.1.351 OAuth
// control-plane ClientHello profile with ML-DSA-65/87/44 prepended to
// signature_algorithms, Node's default cipher order, and no ALPN extension.
func ClaudeOAuthTLSProfile21351() *Profile {
	return &Profile{
		Name:                ClaudeOAuthTLSProfile21351Name,
		CipherSuites:        claudeCodeOAuthCipherSuites(),
		Curves:              claudeCodeCurves(),
		PointFormats:        []uint16{0},
		EnableGREASE:        false,
		SignatureAlgorithms: claudeCodeMLDSASignatureAlgorithms(),
		ALPNProtocols:       []string{"http/1.1"},
		SupportedVersions:   []uint16{utls.VersionTLS13, utls.VersionTLS12},
		KeyShareGroups:      claudeCodeKeyShareGroups(),
		PSKModes:            []uint16{uint16(utls.PskModeDHE)},
		Extensions: []uint16{
			0, 23, 65281, 10, 11, 35, 13, 51, 45, 43,
		},
	}
}

func claudeCodeInferenceCipherSuites() []uint16 {
	return []uint16{
		0x1301, // TLS_AES_128_GCM_SHA256
		0x1302, // TLS_AES_256_GCM_SHA384
		0x1303, // TLS_CHACHA20_POLY1305_SHA256
		0xc02b, // TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256
		0xc02f, // TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256
		0xc02c, // TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384
		0xc030, // TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384
		0xcca9, // TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256
		0xcca8, // TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256
		0xc009, // TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA
		0xc013, // TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA
		0xc00a, // TLS_ECDHE_ECDSA_WITH_AES_256_CBC_SHA
		0xc014, // TLS_ECDHE_RSA_WITH_AES_256_CBC_SHA
		0x009c, // TLS_RSA_WITH_AES_128_GCM_SHA256
		0x009d, // TLS_RSA_WITH_AES_256_GCM_SHA384
		0x002f, // TLS_RSA_WITH_AES_128_CBC_SHA
		0x0035, // TLS_RSA_WITH_AES_256_CBC_SHA
	}
}

func claudeCodeOAuthCipherSuites() []uint16 {
	return []uint16{
		0x1301, // TLS_AES_128_GCM_SHA256
		0x1302, // TLS_AES_256_GCM_SHA384
		0x1303, // TLS_CHACHA20_POLY1305_SHA256
		0xc02f, // TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256
		0xc02b, // TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256
		0xc030, // TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384
		0xc02c, // TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384
		0xc027, // TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA256
		0xcca9, // TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256
		0xcca8, // TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256
		0xc009, // TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA
		0xc013, // TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA
		0xc00a, // TLS_ECDHE_ECDSA_WITH_AES_256_CBC_SHA
		0xc014, // TLS_ECDHE_RSA_WITH_AES_256_CBC_SHA
		0x009c, // TLS_RSA_WITH_AES_128_GCM_SHA256
		0x009d, // TLS_RSA_WITH_AES_256_GCM_SHA384
		0x002f, // TLS_RSA_WITH_AES_128_CBC_SHA
		0x0035, // TLS_RSA_WITH_AES_256_CBC_SHA
	}
}

func claudeCodeCurves() []uint16 {
	return []uint16{
		uint16(utls.X25519MLKEM768), // 4588 (0x11ec)
		uint16(utls.X25519),         // 29
		uint16(utls.CurveP256),      // 23
		uint16(utls.CurveP384),      // 24
	}
}

func claudeCodeKeyShareGroups() []uint16 {
	return []uint16{
		uint16(utls.X25519MLKEM768), // 4588 (0x11ec)
		uint16(utls.X25519),         // 29
	}
}

func claudeCodeBaseSignatureAlgorithms() []uint16 {
	return []uint16{
		0x0403, // ecdsa_secp256r1_sha256
		0x0804, // rsa_pss_rsae_sha256
		0x0401, // rsa_pkcs1_sha256
		0x0503, // ecdsa_secp384r1_sha384
		0x0805, // rsa_pss_rsae_sha384
		0x0501, // rsa_pkcs1_sha384
		0x0806, // rsa_pss_rsae_sha512
		0x0601, // rsa_pkcs1_sha512
		0x0807, // ed25519
		0x0603, // ecdsa_secp521r1_sha512
		0x0201, // rsa_pkcs1_sha1
	}
}

func claudeCodeMLDSASignatureAlgorithms() []uint16 {
	return append(
		[]uint16{ClaudeCodeSignatureMLDSA65, ClaudeCodeSignatureMLDSA87, ClaudeCodeSignatureMLDSA44},
		claudeCodeBaseSignatureAlgorithms()...,
	)
}
