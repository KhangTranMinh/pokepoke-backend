package push_test

import (
	"strings"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/seed"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/server"
)

func TestPush_ShowsTopicsCountsAndSends(t *testing.T) {
	e := server.NewEnv(t)
	seed.Activity(t, e)
	c := e.Login(t)
	body := e.Get(t, c, "/admin/monitor/push")
	server.MustContain(t, body, "random-pokemon-dev", "<td>12 h</td>", "2026-12-15 12:00:00 UTC", "#25 pikachu", "projects/p/messages/0:abc", "failed", "sent")
	server.MustContain(t, body,
		`<dt>Sent</dt><dd class="value">1</dd>`,
		`<div class="kpi bad"><dt>Failed</dt><dd class="value">1</dd>`,
		`<dd class="value">50%</dd>`,
	)
	failed := e.Get(t, c, "/admin/monitor/push?status=failed")
	if strings.Contains(failed, "projects/p/messages/0:abc") {
		t.Error("status filter does not filter")
	}
	other := e.Get(t, c, "/admin/monitor/push?topic=random-pokemon-prod")
	server.MustContain(t, other, "projects/p/messages/0:abc") // unknown topic is ignored, not an empty list
}

func TestPush_DisabledShowsANote(t *testing.T) {
	e := server.NewEnv(t, func(c *admin.Config) { c.PushTopics = nil })
	c := e.Login(t)
	server.MustContain(t, e.Get(t, c, "/admin/monitor/push"), "Push is disabled")
}
