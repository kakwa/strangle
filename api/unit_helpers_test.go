package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/kakwa/strangle/config"
	"github.com/kakwa/strangle/controller"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.uber.org/zap"
)

type helperEnqueuer struct{}

func (helperEnqueuer) EnqueueRun(context.Context, string, string, uint64, bool) (string, error) {
	return "1", nil
}

var _ = Describe("bearerTokenOK", func() {
	s := New(&cfg.ServerConfig{Auth: cfg.AuthConfig{Token: "sekrit"}},
		&controller.Controller{Enqueuer: helperEnqueuer{}}, nil, zap.NewNop())

	cases := []struct {
		name    string
		headers map[string]string
		want    bool
	}{
		{"no headers", nil, false},
		{"empty bearer", map[string]string{"Authorization": "Bearer "}, false},
		{"wrong token", map[string]string{"Authorization": "Bearer wrong"}, false},
		{"right bearer", map[string]string{"Authorization": "Bearer sekrit"}, true},
		{"right webhook header", map[string]string{"X-Strangle-Token": "sekrit"}, true},
		{"webhook header ignored when bearer present", map[string]string{"Authorization": "Bearer wrong", "X-Strangle-Token": "sekrit"}, false},
		{"non-bearer auth scheme", map[string]string{"Authorization": "Basic aWQ9"}, false},
	}
	for _, tc := range cases {
		It(tc.name, func() {
			req := httptest.NewRequest(http.MethodPost, "/api/v1/projects/home/hook", strings.NewReader("{}"))
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			Expect(s.bearerTokenOK(req)).To(Equal(tc.want))
		})
	}
})
