package ark

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/upstream"
)

// execute_test.go checks the request Ark receives and the retained reply.

func TestExecute(t *testing.T) {
	var got *http.Request
	var sent string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		got, sent = r, string(data)
		_, _ = io.WriteString(w, `{"id":"cgt-1"}`)
	}))
	defer server.Close()
	for _, operation := range []Operation{Create, Status, Delete} {
		target := &Target{ProviderID: 7, Operation: operation, URL: server.URL, Token: "secret", Do: server.Client().Do, ReadBody: io.ReadAll}
		result, err := (Executor{}).Execute(context.Background(), upstream.AttemptInput{Protocol: protocol.ProtocolArkVideoTasks, Body: []byte(`{"model":"m"}`), Target: target}, nil)
		require.NoError(t, err)
		require.Equal(t, operation.Method(), got.Method)
		require.Equal(t, "Bearer secret", got.Header.Get("Authorization"))
		if operation == Create {
			require.Equal(t, `{"model":"m"}`, sent)
		} else {
			require.Empty(t, sent)
		}
		require.JSONEq(t, `{"id":"cgt-1"}`, string(result.MediaBody))
		require.NotContains(t, fmt.Sprintf("%v %+v %#v", target, target, target), "secret")
	}
	_, err := (Executor{}).Execute(context.Background(), upstream.AttemptInput{Protocol: protocol.ProtocolArkVideoTasks}, nil)
	require.Error(t, err)
	_, err = (Executor{}).Execute(context.Background(), upstream.AttemptInput{Protocol: protocol.ProtocolEmbeddings, Target: &Target{Do: server.Client().Do, ReadBody: io.ReadAll}}, nil)
	require.Error(t, err)
}
