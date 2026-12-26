//go:build js && wasm

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"syscall/js"
)

func main() {
	handler := newAddon(newJustWatch("https://apis.justwatch.com/graphql", &http.Client{}))
	handle := js.FuncOf(func(_ js.Value, args []js.Value) any {
		method, uri, headers, body, mount := args[0].String(), args[1].String(), args[2].String(), args[3].String(), args[4].String()
		resolve := args[5]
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
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, withMount(request, mount))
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
