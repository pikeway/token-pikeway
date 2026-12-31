package gateway

import "fmt"

// pikeway_client_settings.go rejects header control bytes before settings normalization.
// Validation runs before persistence so trimming cannot turn an invalid header
// into a different accepted value or replace an existing configuration.

func pikewayValidateCodexUserAgent(raw string) error {
	for i := range len(raw) {
		if (raw[i] < ' ' && raw[i] != '\t') || raw[i] == 0x7f {
			return fmt.Errorf("%s must not contain control characters", SettingKeyOpenAICodexUserAgent)
		}
	}
	return nil
}
