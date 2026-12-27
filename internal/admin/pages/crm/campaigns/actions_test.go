package campaigns

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/campaign"
)

func TestCampaignRefusal_EveryKnownErrorIsAPlainAnswer(t *testing.T) {
	for _, tt := range []struct {
		err    error
		status int
	}{
		{campaign.ErrStale, http.StatusConflict},
		{campaign.ErrStatus, http.StatusConflict},
		{campaign.ErrTooLate, http.StatusConflict},
		{campaign.ErrNotFound, http.StatusNotFound},
		{campaign.ErrStopped, http.StatusConflict},
		{campaign.ErrNotTestAccount, http.StatusBadRequest},
		{campaign.ErrNoDevice, http.StatusConflict},
		{campaign.ErrChannel, http.StatusConflict},
		{campaign.ValidationError{}, http.StatusConflict},
	} {
		got, message := campaignRefusal(fmt.Errorf("wrapped: %w", tt.err))
		if got != tt.status || !strings.HasPrefix(message, "Not") {
			t.Errorf("%v: %d %q", tt.err, got, message)
		}
	}
	if got, message := campaignRefusal(errors.New("disk full")); got != 0 || message != "" {
		t.Errorf("unknown error: %d %q", got, message)
	}
}
