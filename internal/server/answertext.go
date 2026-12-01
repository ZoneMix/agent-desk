package server

import (
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"

	"agentdesk/internal/agents"
	"agentdesk/internal/screen"
)

// A question's free-text option ("Type something.") takes a typed answer:
// pick the option, type the text, press Enter. Only that option may carry
// text, and the text is one line without control characters.
const (
	maxAnswerText = 2000
	freeTextLabel = "type something"
	optionSettle  = 300 * time.Millisecond
)

func (s *Server) answerText(r *http.Request, a agents.Agent, p *screen.Prompt, q request) (any, error) {
	if !strings.HasPrefix(strings.ToLower(p.Options[q.N-1].Label), freeTextLabel) {
		return nil, fail(http.StatusBadRequest, "only the free-text option takes typed text")
	}
	text := strings.Map(func(c rune) rune {
		if unicode.IsControl(c) {
			return ' '
		}
		return c
	}, q.Text)
	text = strings.TrimSpace(text)
	if text == "" || len(text) > maxAnswerText {
		return nil, fail(http.StatusBadRequest, "type an answer first")
	}
	logAction(r, "answered with text", q.Key, p.Question)
	if err := agents.Key(a, strconv.Itoa(q.N)); err != nil {
		return nil, fail(http.StatusConflict, err.Error())
	}
	time.Sleep(optionSettle) // let the question open its text box before typing
	if err := agents.Type(a, text); err != nil {
		return nil, fail(http.StatusConflict, err.Error())
	}
	return ok(agents.Type(a, "\r"))
}
