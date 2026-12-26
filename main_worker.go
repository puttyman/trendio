//go:build js && wasm

package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"syscall/js"
	"time"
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

// durableDatabase is the SQLite database of the Durable Object that runs Trendio.
type durableDatabase struct{ run js.Value }

func (d durableDatabase) query(statement string, args ...any) ([][]any, error) {
	reply := d.run.Invoke(statement, js.ValueOf(append([]any{}, args...)))
	if message := reply.Get("error"); !message.IsUndefined() {
		return nil, errors.New(message.String())
	}
	rows := reply.Get("rows")
	result := make([][]any, rows.Length())
	for i := range result {
		row := rows.Index(i)
		result[i] = make([]any, row.Length())
		for column := range result[i] {
			switch value := row.Index(column); value.Type() {
			case js.TypeNumber:
				result[i][column] = int64(value.Float())
			case js.TypeString:
				result[i][column] = value.String()
			}
		}
	}
	return result, nil
}

// Durable Objects reclaim free space themselves.
func (durableDatabase) compact() error { return nil }

// Workers Free allows 50 outgoing requests per run. The alarm continues with the rest.
const alarmRequestLimit = 40

func main() {
	host := js.Global().Get("trendioHost")
	library, err := newLibrary(newJustWatch(justWatchEndpoint(), &http.Client{}), durableDatabase{host.Get("query")}, refreshInterval())
	if err != nil {
		log.Fatalf("Opening the database: %v", err)
	}
	setAlarm := host.Get("setAlarm")
	schedule := func(next time.Time) {
		if !next.IsZero() {
			setAlarm.Invoke(next.UnixMilli())
		}
	}
	library.wake = func() { schedule(time.Now()) }
	if _, next, err := library.schedule(); err == nil {
		schedule(next)
	}
	refresh := js.FuncOf(func(_ js.Value, args []js.Value) any {
		resolve := args[0]
		go func() {
			schedule(library.refreshDue(context.Background(), alarmRequestLimit))
			resolve.Invoke()
		}()
		return nil
	})
	js.Global().Set("trendioRefresh", refresh)
	handler := newAddon(library, workerProfiles{})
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
