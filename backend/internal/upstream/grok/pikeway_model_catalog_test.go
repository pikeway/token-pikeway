package grok

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// pikeway_model_catalog_test.go protects catalog shape and protocol-ID precedence.

func TestParsePikewayModelCatalog(t *testing.T) {
	models, err := ParsePikewayModelCatalog([]byte(`{"data":[{"id":"display","model":"Custom-ID"},"Custom-ID"],"models":[{"_meta":{"model_id":"Other-ID"}}]}`))
	require.NoError(t, err)
	require.Equal(t, []string{"Custom-ID", "Other-ID"}, models)
	for _, body := range []string{`null`, `{}`, `{"data":[]}`, `{"data":null}`, `{"data":[null]}`, `{"data":[{"id":"x"}],"error":{"message":"failed"}}`, `{"data":[{"id":"x"}]} trailing`} {
		_, err := ParsePikewayModelCatalog([]byte(body))
		require.Error(t, err, body)
	}
}
