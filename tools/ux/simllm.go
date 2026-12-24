package main

// The owner simulator's and the judge's model calls: OpenAI chat
// completions through the run's relay (its unix socket, so they are
// counted with the agent's), or straight to a URL (tests, a judge rerun).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"
)

type simLLM interface {
	Chat(who, model, system, user string) (string, error)
}

type simHTTPLLM struct {
	base   string // http://relay/v1 or the gateway's URL
	client *http.Client
}

// newSimLLM is a client for addr: "unix:PATH" (the relay's socket, with
// path the gateway's URL path, e.g. /v1) or an http(s) URL.
func newSimLLM(addr, path string) (*simHTTPLLM, error) {
	if sock, ok := strings.CutPrefix(addr, "unix:"); ok {
		tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", sock)
		}}
		return &simHTTPLLM{base: "http://relay" + strings.TrimRight(path, "/"), client: &http.Client{Transport: tr, Timeout: 15 * time.Minute}}, nil
	}
	if strings.HasPrefix(addr, "http://") || strings.HasPrefix(addr, "https://") {
		return &simHTTPLLM{base: strings.TrimRight(addr, "/"), client: &http.Client{Timeout: 15 * time.Minute}}, nil
	}
	return nil, fmt.Errorf("-llm %q: unix:PATH or an http(s) URL", addr)
}

// runSimPing is a run's preflight: one tiny call through the relay, so a
// model that cannot answer (not loaded, a wrong name) stops the sim
// before a machine starts, with the gateway's own words.
func runSimPing(args []string) error {
	fs := flag.NewFlagSet("ping", flag.ExitOnError)
	addr := fs.String("llm", "", "unix:RELAY.sock or a URL")
	path := fs.String("llm-path", "/v1", "the gateway's path, through the relay's socket")
	model := fs.String("model", "", "the model")
	_ = fs.Parse(args)
	c, err := newSimLLM(*addr, *path)
	if err != nil {
		return err
	}
	c.client.Timeout = 3 * time.Minute // a model being loaded answers late
	if _, err := c.Chat("preflight", *model, "Answer with one word.", "Say ok."); err != nil {
		return fmt.Errorf("%s does not answer: %w", *model, err)
	}
	return nil
}

var thinkBlock = regexp.MustCompile(`(?s)<think>.*?</think>`)

func (c *simHTTPLLM) Chat(who, model, system, user string) (string, error) {
	body, _ := json.Marshal(map[string]any{
		"model": model,
		"messages": []map[string]string{
			{"role": "system", "content": system},
			{"role": "user", "content": user},
		},
		"temperature": map[string]float64{"owner": 0.7, "judge": 0}[who],
		"stream":      false,
	})
	req, err := http.NewRequest(http.MethodPost, c.base+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Ux-Sim-Who", who)
	resp, err := c.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("the model: %d %s", resp.StatusCode, cut(strings.TrimSpace(string(b)), 300))
	}
	var r struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(b, &r); err != nil || len(r.Choices) == 0 {
		return "", fmt.Errorf("the model's answer is not a chat completion: %s", cut(string(b), 300))
	}
	return strings.TrimSpace(thinkBlock.ReplaceAllString(r.Choices[0].Message.Content, "")), nil
}

// jsonObject is the first {…} in s that parses into v: a model's answer
// may wrap its JSON in prose or a fence.
func jsonObject(s string, v any) error {
	for i := strings.Index(s, "{"); i >= 0; {
		depth, inStr, esc := 0, false, false
		for j := i; j < len(s); j++ {
			ch := s[j]
			switch {
			case esc:
				esc = false
			case inStr && ch == '\\':
				esc = true
			case ch == '"':
				inStr = !inStr
			case inStr:
			case ch == '{':
				depth++
			case ch == '}':
				depth--
				if depth == 0 {
					if json.Unmarshal([]byte(s[i:j+1]), v) == nil {
						return nil
					}
					j = len(s)
				}
			}
		}
		k := strings.Index(s[i+1:], "{")
		if k < 0 {
			break
		}
		i += 1 + k
	}
	return errors.New("no JSON object in the answer")
}
