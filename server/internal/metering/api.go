package metering

import (
	"net/http"
	"strconv"
	"time"

	"hoard.sharath.page/server/internal/api"
	"hoard.sharath.page/server/internal/auth"
)

// Routes exposes usage on the core API:
//
//	GET /usage/daily?days=30[&appId=...]   org's per-app daily rows
//	GET /apps/{id}/usage?days=30           one app's daily rows
//
// Counters land with a few seconds' delay (see Meter.Run); Flush on the
// request path keeps the numbers a caller just caused visible.
func (m *Meter) Routes() []api.Route {
	return []api.Route{
		{Pattern: "GET /usage/daily", Handler: func(w http.ResponseWriter, r *http.Request) error {
			return m.serveDaily(w, r, r.URL.Query().Get("appId"))
		}},
		{Pattern: "GET /apps/{id}/usage", Handler: func(w http.ResponseWriter, r *http.Request) error {
			return m.serveDaily(w, r, r.PathValue("id"))
		}},
	}
}

func (m *Meter) serveDaily(w http.ResponseWriter, r *http.Request, appID string) error {
	orgID, err := auth.RequireActiveOrg(api.PrincipalOf(r))
	if err != nil {
		return err
	}
	days := 30
	if v := r.URL.Query().Get("days"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 366 {
			return api.Error(http.StatusBadRequest, "invalid", "days must be 1..366.")
		}
		days = n
	}
	if err := m.Flush(r.Context()); err != nil {
		return err
	}
	since := Day(m.now().Add(-time.Duration(days-1) * 24 * time.Hour))
	rows, err := Daily(r.Context(), m.st.DB(), orgID, appID, since)
	if err != nil {
		return err
	}
	var total Counters
	for _, row := range rows {
		total.add(row.Counters)
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"since": since, "days": rows, "total": total})
	return nil
}
