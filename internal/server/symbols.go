package server

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"supplydemand/internal/yahoo"
)

var fetchDaily = yahoo.FetchDaily

func normalizeTicker(s string) string {
	return strings.ReplaceAll(strings.ToUpper(strings.TrimSpace(s)), ".", "-")
}

func (s *Server) addSymbol(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Symbol string `json:"symbol"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&body); err != nil {
		http.Error(w, fmt.Sprintf("invalid request body: %v", err), http.StatusBadRequest)
		return
	}
	symbol := normalizeTicker(body.Symbol)
	if !tickerRe.MatchString(symbol) {
		http.Error(w, fmt.Sprintf("invalid ticker %q", body.Symbol), http.StatusBadRequest)
		return
	}
	if s.tracked(symbol) {
		writeJSON(w, "/api/symbols", map[string]any{"symbol": symbol, "added": false})
		return
	}
	syncedAt := time.Now()
	bars, err := fetchDaily(symbol, "5y")
	if err != nil || len(bars) == 0 {
		http.Error(w, fmt.Sprintf("Yahoo Finance has no price history for %q", symbol), http.StatusBadRequest)
		return
	}
	if err := s.store.UpsertSymbol(symbol); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if err := s.store.ReplaceHistory(symbol, bars, syncedAt); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	log.Printf("now tracking %s (%d bars)", symbol, len(bars))
	if s.config.SymbolsChanged != nil {
		s.config.SymbolsChanged()
	}
	writeJSON(w, "/api/symbols", map[string]any{"symbol": symbol, "added": true, "bars": len(bars)})
}

func (s *Server) removeSymbol(w http.ResponseWriter, r *http.Request) {
	symbol := normalizeTicker(r.URL.Query().Get("symbol"))
	found, err := s.store.DeleteSymbol(symbol)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if !found {
		http.Error(w, fmt.Sprintf("unknown symbol %q", symbol), http.StatusNotFound)
		return
	}
	log.Printf("stopped tracking %s", symbol)
	if s.config.SymbolsChanged != nil {
		s.config.SymbolsChanged()
	}
	w.WriteHeader(http.StatusNoContent)
}
