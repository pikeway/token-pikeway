package tlsfingerprint

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"

	utls "github.com/refraction-networking/utls" //nolint:revive // The package is named tls; the alias distinguishes it from crypto/tls.
)

// profile_claude_code_test.go pins the Claude Code 2.1.334 and 2.1.351 profile
// lists and verifies that local dialer construction and uTLS preset application
// produce the expected ClientHello fingerprints, key shares, and ALPN behavior.

func TestClaudeCodeProfilesFieldOrder(t *testing.T) {
	t.Parallel()

	inferenceCiphers := []uint16{0x1301, 0x1302, 0x1303, 0xc02b, 0xc02f, 0xc02c, 0xc030, 0xcca9, 0xcca8, 0xc009, 0xc013, 0xc00a, 0xc014, 0x009c, 0x009d, 0x002f, 0x0035}
	oauthCiphers := []uint16{0x1301, 0x1302, 0x1303, 0xc02f, 0xc02b, 0xc030, 0xc02c, 0xc027, 0xcca9, 0xcca8, 0xc009, 0xc013, 0xc00a, 0xc014, 0x009c, 0x009d, 0x002f, 0x0035}
	baseSigAlgs := []uint16{1027, 2052, 1025, 1283, 2053, 1281, 2054, 1537, 2055, 1539, 513}
	mldsaSigAlgs := []uint16{2309, 2310, 2308, 1027, 2052, 1025, 1283, 2053, 1281, 2054, 1537, 2055, 1539, 513}
	curves := []uint16{4588, 29, 23, 24}
	keyShares := []uint16{4588, 29}
	inferenceExts := []uint16{0, 23, 65281, 10, 11, 35, 16, 5, 13, 18, 51, 45, 43}
	oauthExts := []uint16{0, 23, 65281, 10, 11, 35, 13, 51, 45, 43}

	tests := []struct {
		name       string
		construct  func() *Profile
		wantName   string
		wantCipher []uint16
		wantSigAlg []uint16
		wantExts   []uint16
		wantALPN   []string
	}{
		{
			name:       "21334 inference",
			construct:  ClaudeCodeTLSProfile21334,
			wantName:   ClaudeCodeTLSProfile21334Name,
			wantCipher: inferenceCiphers,
			wantSigAlg: baseSigAlgs,
			wantExts:   inferenceExts,
			wantALPN:   []string{"http/1.1"},
		},
		{
			name:       "21334 oauth",
			construct:  ClaudeOAuthTLSProfile21334,
			wantName:   ClaudeOAuthTLSProfile21334Name,
			wantCipher: oauthCiphers,
			wantSigAlg: baseSigAlgs,
			wantExts:   oauthExts,
			wantALPN:   []string{"http/1.1"},
		},
		{
			name:       "21351 inference",
			construct:  ClaudeCodeTLSProfile21351,
			wantName:   ClaudeCodeTLSProfile21351Name,
			wantCipher: inferenceCiphers,
			wantSigAlg: mldsaSigAlgs,
			wantExts:   inferenceExts,
			wantALPN:   []string{"http/1.1"},
		},
		{
			name:       "21351 oauth",
			construct:  ClaudeOAuthTLSProfile21351,
			wantName:   ClaudeOAuthTLSProfile21351Name,
			wantCipher: oauthCiphers,
			wantSigAlg: mldsaSigAlgs,
			wantExts:   oauthExts,
			wantALPN:   []string{"http/1.1"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			profile := tc.construct()
			if profile.Name != tc.wantName {
				t.Fatalf("Name = %q, want %q", profile.Name, tc.wantName)
			}
			if !slices.Equal(profile.CipherSuites, tc.wantCipher) {
				t.Fatalf("CipherSuites = %v, want %v", profile.CipherSuites, tc.wantCipher)
			}
			if !slices.Equal(profile.Curves, curves) {
				t.Fatalf("Curves = %v, want %v", profile.Curves, curves)
			}
			if !slices.Equal(profile.KeyShareGroups, keyShares) {
				t.Fatalf("KeyShareGroups = %v, want %v", profile.KeyShareGroups, keyShares)
			}
			if !slices.Equal(profile.PointFormats, []uint16{0}) {
				t.Fatalf("PointFormats = %v, want [0]", profile.PointFormats)
			}
			if !slices.Equal(profile.SignatureAlgorithms, tc.wantSigAlg) {
				t.Fatalf("SignatureAlgorithms = %v, want %v", profile.SignatureAlgorithms, tc.wantSigAlg)
			}
			if !slices.Equal(profile.Extensions, tc.wantExts) {
				t.Fatalf("Extensions = %v, want %v", profile.Extensions, tc.wantExts)
			}
			if !slices.Equal(profile.ALPNProtocols, tc.wantALPN) {
				t.Fatalf("ALPNProtocols = %v, want %v", profile.ALPNProtocols, tc.wantALPN)
			}
			if !slices.Equal(profile.SupportedVersions, []uint16{0x0304, 0x0303}) {
				t.Fatalf("SupportedVersions = %v, want [772 771]", profile.SupportedVersions)
			}
			if !slices.Equal(profile.PSKModes, []uint16{uint16(utls.PskModeDHE)}) {
				t.Fatalf("PSKModes = %v, want [1]", profile.PSKModes)
			}
			if profile.EnableGREASE {
				t.Fatal("EnableGREASE = true, want false for native BoringSSL capture")
			}
			if slices.Contains(profile.Extensions, 21) || slices.Contains(profile.Extensions, 41) {
				t.Fatalf("fresh extension list must omit padding (21) and pre_shared_key (41): %v", profile.Extensions)
			}
			wantALPNExt := tc.wantName == ClaudeCodeTLSProfile21334Name || tc.wantName == ClaudeCodeTLSProfile21351Name
			if slices.Contains(profile.Extensions, 16) != wantALPNExt {
				t.Fatalf("Extensions ALPN presence = %v, want %v: %v", !wantALPNExt, wantALPNExt, profile.Extensions)
			}
			if SupportsHTTP2(profile) {
				t.Fatal("SupportsHTTP2 = true, want false for Claude Code HTTP/1.1 ClientHello")
			}
			if HTTP1OnlyProfile(profile) != profile {
				t.Fatal("HTTP1OnlyProfile on an HTTP/1-only profile should return the same profile")
			}

			// ML-DSA prefix and hybrid constants must keep exact codepoint values.
			if ClaudeCodeSignatureMLDSA65 != 0x0905 || ClaudeCodeSignatureMLDSA87 != 0x0906 || ClaudeCodeSignatureMLDSA44 != 0x0904 {
				t.Fatalf("ML-DSA codepoints = %#x/%#x/%#x", ClaudeCodeSignatureMLDSA65, ClaudeCodeSignatureMLDSA87, ClaudeCodeSignatureMLDSA44)
			}
			if uint16(utls.X25519MLKEM768) != 4588 {
				t.Fatalf("utls.X25519MLKEM768 = %d, want 4588", utls.X25519MLKEM768)
			}
		})
	}
}

func TestClaudeCodeProfilesIndependentSlices(t *testing.T) {
	t.Parallel()

	for _, construct := range []func() *Profile{
		ClaudeCodeTLSProfile21334,
		ClaudeOAuthTLSProfile21334,
		ClaudeCodeTLSProfile21351,
		ClaudeOAuthTLSProfile21351,
	} {
		first := construct()
		second := construct()
		if first == second {
			t.Fatal("constructors must return distinct Profile pointers")
		}
		first.CipherSuites[0] = 0
		first.Curves[0] = 0
		first.SignatureAlgorithms[0] = 0
		first.Extensions[0] = 999
		first.KeyShareGroups[0] = 0
		first.ALPNProtocols[0] = "mutated"
		third := construct()
		if second.CipherSuites[0] == 0 || third.CipherSuites[0] == 0 ||
			second.Curves[0] == 0 || third.Curves[0] == 0 ||
			second.SignatureAlgorithms[0] == 0 || third.SignatureAlgorithms[0] == 0 ||
			second.Extensions[0] != 0 || third.Extensions[0] != 0 ||
			second.KeyShareGroups[0] == 0 || third.KeyShareGroups[0] == 0 ||
			second.ALPNProtocols[0] != "http/1.1" || third.ALPNProtocols[0] != "http/1.1" {
			t.Fatal("mutating one returned profile leaked into another profile")
		}
	}
}

func TestClaudeCodeProfilesDialerConstructionAndWireCapture(t *testing.T) {
	t.Parallel()

	httpProxy, errProxy := url.Parse("http://127.0.0.1:8080")
	if errProxy != nil {
		t.Fatalf("parse http proxy URL: %v", errProxy)
	}
	socksProxy, errSocks := url.Parse("socks5://127.0.0.1:1080")
	if errSocks != nil {
		t.Fatalf("parse socks proxy URL: %v", errSocks)
	}

	tests := []struct {
		name        string
		construct   func() *Profile
		wantBodyLen int
		wantJA3     string
		wantJA3Hash string
		wantJA4     string
		wantSigAlgs []uint16
		wantALPN    []string
		wantExtIDs  []uint16
	}{
		{
			name:        "21334 inference",
			construct:   ClaudeCodeTLSProfile21334,
			wantBodyLen: 1499,
			wantJA3:     "771,4865-4866-4867-49195-49199-49196-49200-52393-52392-49161-49171-49162-49172-156-157-47-53,0-23-65281-10-11-35-16-5-13-18-51-45-43,4588-29-23-24,0",
			wantJA3Hash: "1523504b38f0fae0d881d4b6554aac1b",
			wantJA4:     "t13d1713h1_5b57614c22b0_7f527383e249",
			wantSigAlgs: []uint16{1027, 2052, 1025, 1283, 2053, 1281, 2054, 1537, 2055, 1539, 513},
			wantALPN:    []string{"http/1.1"},
			wantExtIDs:  []uint16{0, 23, 65281, 10, 11, 35, 16, 5, 13, 18, 51, 45, 43},
		},
		{
			name:        "21334 oauth",
			construct:   ClaudeOAuthTLSProfile21334,
			wantBodyLen: 1473,
			wantJA3:     "771,4865-4866-4867-49199-49195-49200-49196-49191-52393-52392-49161-49171-49162-49172-156-157-47-53,0-23-65281-10-11-35-13-51-45-43,4588-29-23-24,0",
			wantJA3Hash: "5355e3851d76d069ab8a98fdb51cf1b4",
			wantJA4:     "t13d181000_5d04281c6031_25d8bb11352d",
			wantSigAlgs: []uint16{1027, 2052, 1025, 1283, 2053, 1281, 2054, 1537, 2055, 1539, 513},
			wantALPN:    nil,
			wantExtIDs:  []uint16{0, 23, 65281, 10, 11, 35, 13, 51, 45, 43},
		},
		{
			name:        "21351 inference",
			construct:   ClaudeCodeTLSProfile21351,
			wantBodyLen: 1505,
			wantJA3:     "771,4865-4866-4867-49195-49199-49196-49200-52393-52392-49161-49171-49162-49172-156-157-47-53,0-23-65281-10-11-35-16-5-13-18-51-45-43,4588-29-23-24,0",
			wantJA3Hash: "1523504b38f0fae0d881d4b6554aac1b",
			wantJA4:     "t13d1713h1_5b57614c22b0_cede769a2fb3",
			wantSigAlgs: []uint16{2309, 2310, 2308, 1027, 2052, 1025, 1283, 2053, 1281, 2054, 1537, 2055, 1539, 513},
			wantALPN:    []string{"http/1.1"},
			wantExtIDs:  []uint16{0, 23, 65281, 10, 11, 35, 16, 5, 13, 18, 51, 45, 43},
		},
		{
			name:        "21351 oauth",
			construct:   ClaudeOAuthTLSProfile21351,
			wantBodyLen: 1479,
			wantJA3:     "771,4865-4866-4867-49199-49195-49200-49196-49191-52393-52392-49161-49171-49162-49172-156-157-47-53,0-23-65281-10-11-35-13-51-45-43,4588-29-23-24,0",
			wantJA3Hash: "5355e3851d76d069ab8a98fdb51cf1b4",
			wantJA4:     "t13d181000_5d04281c6031_be631e386201",
			wantSigAlgs: []uint16{2309, 2310, 2308, 1027, 2052, 1025, 1283, 2053, 1281, 2054, 1537, 2055, 1539, 513},
			wantALPN:    nil,
			wantExtIDs:  []uint16{0, 23, 65281, 10, 11, 35, 13, 51, 45, 43},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			profile := tc.construct()

			// Pure constructor checks for all three local dialer flavors.
			direct := NewDialer(profile, nil)
			if direct == nil || direct.profile != profile {
				t.Fatal("NewDialer did not retain profile")
			}
			httpDialer := NewHTTPProxyDialer(profile, httpProxy)
			if httpDialer == nil || httpDialer.profile != profile {
				t.Fatal("NewHTTPProxyDialer did not retain profile")
			}
			socksDialer := NewSOCKS5ProxyDialer(profile, socksProxy)
			if socksDialer == nil || socksDialer.profile != profile {
				t.Fatal("NewSOCKS5ProxyDialer did not retain profile")
			}

			spec := buildClientHelloSpecFromProfile(profile)
			if spec == nil || !slices.Equal(spec.CipherSuites, profile.CipherSuites) {
				t.Fatalf("built spec ciphers = %v", spec.CipherSuites)
			}
			if len(spec.Extensions) != len(profile.Extensions) {
				t.Fatalf("built spec extension count = %d, want %d", len(spec.Extensions), len(profile.Extensions))
			}
			var sigAlgsFromSpec []uint16
			for _, ext := range spec.Extensions {
				if sigExt, okSig := ext.(*utls.SignatureAlgorithmsExtension); okSig {
					sigAlgsFromSpec = toUint16SigAlgs(sigExt.SupportedSignatureAlgorithms)
					break
				}
			}
			if !slices.Equal(sigAlgsFromSpec, tc.wantSigAlgs) {
				t.Fatalf("spec signature_algorithms = %v, want %v", sigAlgsFromSpec, tc.wantSigAlgs)
			}

			tlsConn := utls.UClient(nil, &utls.Config{ServerName: "api.anthropic.com"}, utls.HelloCustom)
			if errApply := tlsConn.ApplyPreset(spec); errApply != nil {
				t.Fatalf("ApplyPreset: %v", errApply)
			}
			if errBuild := tlsConn.BuildHandshakeState(); errBuild != nil {
				t.Fatalf("BuildHandshakeState: %v", errBuild)
			}

			hello := tlsConn.HandshakeState.Hello
			if len(hello.KeyShares) != 2 || hello.KeyShares[0].Group != utls.X25519MLKEM768 || hello.KeyShares[1].Group != utls.X25519 {
				t.Fatalf("wire key share groups = %+v, want X25519MLKEM768 then X25519", hello.KeyShares)
			}
			hybrid := hello.KeyShares[0].Data
			classical := hello.KeyShares[1].Data
			if len(hybrid) != 1216 || len(classical) != 32 {
				t.Fatalf("key share lengths = %d and %d, want 1216 and 32", len(hybrid), len(classical))
			}
			if bytes.Equal(hybrid[1184:], classical) {
				t.Fatal("X25519MLKEM768 and X25519 key shares reuse one X25519 key")
			}
			if !slices.Equal(hello.SupportedVersions, profile.SupportedVersions) {
				t.Fatalf("wire supported_versions = %v, want %v", hello.SupportedVersions, profile.SupportedVersions)
			}

			rawHello := hello.Raw
			record := make([]byte, 5+len(rawHello))
			record[0] = 22
			record[1] = 3
			record[2] = 1
			record[3] = byte(len(rawHello) >> 8)
			record[4] = byte(len(rawHello))
			copy(record[5:], rawHello)
			captured, errCapture := ParseCapturedClientHello(record)
			if errCapture != nil {
				t.Fatalf("ParseCapturedClientHello: %v", errCapture)
			}
			if gotLen := len(record) - 9; gotLen != tc.wantBodyLen {
				t.Fatalf("ClientHello body length = %d, want %d", gotLen, tc.wantBodyLen)
			}
			if captured.JA3Raw != tc.wantJA3 || captured.JA3Hash != tc.wantJA3Hash {
				t.Fatalf("JA3 = %s (%s), want %s (%s)", captured.JA3Raw, captured.JA3Hash, tc.wantJA3, tc.wantJA3Hash)
			}
			if !slices.Equal(captured.SignatureAlgorithms, tc.wantSigAlgs) {
				t.Fatalf("wire signature_algorithms = %v, want %v", captured.SignatureAlgorithms, tc.wantSigAlgs)
			}
			if !slices.Equal(captured.Extensions, tc.wantExtIDs) {
				t.Fatalf("wire extensions = %v, want %v", captured.Extensions, tc.wantExtIDs)
			}
			if !slices.Equal(captured.Curves, []uint16{4588, 29, 23, 24}) {
				t.Fatalf("wire curves = %v", captured.Curves)
			}
			if !slices.Equal(captured.KeyShareGroups, []uint16{4588, 29}) {
				t.Fatalf("wire key share groups = %v", captured.KeyShareGroups)
			}
			if !slices.Equal(captured.ALPNProtocols, tc.wantALPN) {
				t.Fatalf("wire ALPN = %v, want %v", captured.ALPNProtocols, tc.wantALPN)
			}
			if gotJA4 := claudeCodeTestJA4(captured); gotJA4 != tc.wantJA4 {
				t.Fatalf("JA4 = %s, want %s", gotJA4, tc.wantJA4)
			}
		})
	}
}

func toUint16SigAlgs(schemes []utls.SignatureScheme) []uint16 {
	out := make([]uint16, len(schemes))
	for i, scheme := range schemes {
		out[i] = uint16(scheme)
	}
	return out
}

func claudeCodeTestJA4(captured *CapturedClientHello) string {
	tlsVer := "12"
	if slices.Contains(captured.SupportedVersions, 0x0304) {
		tlsVer = "13"
	}
	sni := "i"
	if slices.Contains(captured.Extensions, 0) {
		sni = "d"
	}
	alpnTag := "00"
	if len(captured.ALPNProtocols) > 0 && captured.ALPNProtocols[0] != "" {
		first := captured.ALPNProtocols[0]
		alpnTag = string([]byte{first[0], first[len(first)-1]})
	}

	sortedCiphers := slices.Clone(captured.CipherSuites)
	slices.Sort(sortedCiphers)
	cipherHex := make([]string, len(sortedCiphers))
	for i, cipher := range sortedCiphers {
		cipherHex[i] = fmt.Sprintf("%04x", cipher)
	}
	ja4B := sha256.Sum256([]byte(strings.Join(cipherHex, ",")))

	sortedExts := make([]uint16, 0, len(captured.Extensions))
	for _, ext := range captured.Extensions {
		if ext == 0 || ext == 16 {
			continue
		}
		sortedExts = append(sortedExts, ext)
	}
	slices.Sort(sortedExts)
	extHex := make([]string, len(sortedExts))
	for i, ext := range sortedExts {
		extHex[i] = fmt.Sprintf("%04x", ext)
	}
	sigHex := make([]string, len(captured.SignatureAlgorithms))
	for i, sig := range captured.SignatureAlgorithms {
		sigHex[i] = fmt.Sprintf("%04x", sig)
	}
	ja4C := sha256.Sum256([]byte(strings.Join(extHex, ",") + "_" + strings.Join(sigHex, ",")))

	return fmt.Sprintf("t%s%s%02d%02d%s_%s_%s",
		tlsVer, sni, len(captured.CipherSuites), len(captured.Extensions), alpnTag,
		hex.EncodeToString(ja4B[:])[:12], hex.EncodeToString(ja4C[:])[:12],
	)
}
