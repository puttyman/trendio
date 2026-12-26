//go:build js && wasm

package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"syscall/js"
)

type workerProfiles struct{}
type profileBridgeKey struct{}

func (workerProfiles) load(ctx context.Context, id string) ([]byte, error) {
	data, err := callProfileStorage(ctx, id, nil)
	if err != nil {
		return nil, err
	}
	if data.IsNull() || data.IsUndefined() {
		return nil, errProfileMissing
	}
	return []byte(data.String()), nil
}

func (workerProfiles) save(ctx context.Context, id string, data []byte) error {
	_, err := callProfileStorage(ctx, id, string(data))
	return err
}

func callProfileStorage(ctx context.Context, id string, data any) (js.Value, error) {
	type result struct {
		value js.Value
		err   error
	}
	outcome := make(chan result, 1)
	resolve := js.FuncOf(func(_ js.Value, args []js.Value) any {
		outcome <- result{value: args[0]}
		return nil
	})
	reject := js.FuncOf(func(_ js.Value, _ []js.Value) any {
		outcome <- result{err: errors.New("Worker profile storage request failed")}
		return nil
	})
	defer resolve.Release()
	defer reject.Release()
	storage := ctx.Value(profileBridgeKey{}).(js.Value)
	storage.Invoke(id, data).Call("then", resolve, reject)
	reply := <-outcome
	return reply.value, reply.err
}

func main() {
	handler := newAddon(newJustWatch("https://apis.justwatch.com/graphql", &http.Client{}), workerProfiles{})
	handle := js.FuncOf(func(_ js.Value, args []js.Value) any {
		method, uri, headers, body := args[0].String(), args[1].String(), args[2].String(), args[3].String()
		key, storage, resolve := args[4], args[5], args[6]
		go func() {
			request, err := http.NewRequest(method, uri, strings.NewReader(body))
			if err != nil {
				resolve.Invoke(http.StatusBadRequest, "{}", "Invalid request")
				return
			}
			var fields http.Header
			if err := json.Unmarshal([]byte(headers), &fields); err != nil {
				resolve.Invoke(http.StatusBadRequest, "{}", "Invalid headers")
				return
			}
			for name, values := range fields {
				request.Header[http.CanonicalHeaderKey(name)] = values
			}
			request = request.WithContext(context.WithValue(request.Context(), profileBridgeKey{}, storage))
			response := httptest.NewRecorder()
			protectAddon(handler, key.String(), !key.IsNull() && !key.IsUndefined()).ServeHTTP(response, request)
			result := response.Result()
			encoded, err := json.Marshal(result.Header)
			if err != nil {
				resolve.Invoke(http.StatusInternalServerError, "{}", "Unexpected response")
				return
			}
			resolve.Invoke(result.StatusCode, string(encoded), response.Body.String())
		}()
		return nil
	})
	js.Global().Set("trendioHandle", handle)
	select {}
}
