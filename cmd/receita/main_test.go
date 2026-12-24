package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestList(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "PROPFIND" {
			t.Errorf("unexpected %s", r.Method)
		}
		w.WriteHeader(207)
		fmt.Fprint(w, `<multistatus xmlns="DAV:"><response><href>/2026-12/</href><propstat><prop><resourcetype><collection/></resourcetype></prop><status>HTTP/1.1 200 OK</status></propstat></response></multistatus>`)
	}))
	defer server.Close()
	var out bytes.Buffer
	if err := run(context.Background(), []string{"-listar", "-origem", server.URL}, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if !json.Valid(out.Bytes()) || !strings.Contains(out.String(), "2026-12") {
		t.Fatal(out.String())
	}
}

func TestInvalidInput(t *testing.T) {
	for _, args := range [][]string{
		{}, {"-listar", "-competencia", "2026-13"}, {"-listar", "-competencia", "../teste"},
		{"-origem", "http://example.com", "-listar"}, {"-origem", "https://user@example.com/", "-listar"},
		{"-listar", "-tentativas", "0"}, {"-listar", "-max-arquivo", "-1"}, {"-listar", "-timeout", "0s"},
		{"-listar", "extra"},
	} {
		if err := run(context.Background(), args, io.Discard, io.Discard); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
}
