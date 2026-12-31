package anthropic

// pikeway_fingerprint_validation.go validates raw client headers and isolates cached values.
// Header validation does not remove source markers or change accepted versions.
// Cache repairs work on a value copy so a shared cache implementation cannot be
// changed by a read whose later persistence fails.

func pikewayFingerprintHeaderValid(raw string) bool {
	for i := range len(raw) {
		if (raw[i] < ' ' && raw[i] != '\t') || raw[i] == 0x7f {
			return false
		}
	}
	return true
}

func pikewayCloneFingerprint(fp *Fingerprint) *Fingerprint {
	if fp == nil {
		return nil
	}
	clone := *fp
	return &clone
}
