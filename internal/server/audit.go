package server

import (
	"log"
	"net/http"
	"strings"
)

// logAction records actions that act on an agent for you (answering a
// prompt, pressing a key, switching to bypass) in server.log, with what
// sent them, so "who answered this?" always has an answer.
func logAction(r *http.Request, what, key, detail string) {
	via := "app cookie"
	if strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
		via = "bearer token"
	}
	ua := r.UserAgent()
	if len(ua) > 120 {
		ua = ua[:120]
	}
	log.Printf("%s %q %q via %s (%s)", what, key, detail, via, ua) // quoted: a key from a request cannot start a forged line
}
