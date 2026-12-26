package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"cmd184psu/unified-webapp/internal/issuetracker/models"
	"cmd184psu/unified-webapp/internal/issuetracker/store"
)

const burndownDayLayout = "2006-01-02"

func (a *API) listBurnDownCharts(w http.ResponseWriter, r *http.Request) {
	charts, err := a.Store.ListBurnDownCharts()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, charts)
}

func (a *API) createBurnDownChart(w http.ResponseWriter, r *http.Request) {
	var in models.BurnDownChart
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	in.ID = 0
	chart, err := a.Store.CreateBurnDownChart(in)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 201, chart)
}

func (a *API) updateBurndownChart(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 404, "burndown chart not found")
		return
	}
	var in models.BurnDownChart
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	chart, err := a.Store.UpdateBurnDownChart(id, in)
	if errors.Is(err, store.ErrBurnDownChartNotFound) {
		writeErr(w, 404, err.Error())
		return
	}
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, chart)
}

func (a *API) deleteBurndownChart(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 404, "burndown chart not found")
		return
	}
	err = a.Store.DeleteBurnDownChart(id)
	if errors.Is(err, store.ErrBurnDownChartNotFound) {
		writeErr(w, 404, err.Error())
		return
	}
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	w.WriteHeader(204)
}

// burndownChartParam reads the required numeric chart query parameter.
func burndownChartParam(w http.ResponseWriter, r *http.Request) (int64, bool) {
	raw := r.URL.Query().Get("chart")
	if raw == "" {
		writeErr(w, 400, "chart parameter is required")
		return 0, false
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		writeErr(w, 400, "chart parameter must be a number")
		return 0, false
	}
	return id, true
}

// burndownLoadChart fetches the chart named by the request query or writes the
// 404/500 error response and returns nil.
func (a *API) burndownLoadChart(w http.ResponseWriter, id int64) *models.BurnDownChart {
	chart, err := a.Store.GetBurnDownChart(id)
	if errors.Is(err, store.ErrBurnDownChartNotFound) {
		writeErr(w, 404, err.Error())
		return nil
	}
	if err != nil {
		writeErr(w, 500, err.Error())
		return nil
	}
	return chart
}

func (a *API) getBurnDown(w http.ResponseWriter, r *http.Request) {
	chartID, ok := burndownChartParam(w, r)
	if !ok {
		return
	}
	today := time.Now().UTC().Format(burndownDayLayout)
	asof := r.URL.Query().Get("asof")
	if asof == "" {
		asof = today
	}
	if _, err := store.ParseDay(asof); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if asof > today {
		writeErr(w, 400, "asof is after today")
		return
	}
	chart := a.burndownLoadChart(w, chartID)
	if chart == nil {
		return
	}
	day, err := a.Store.BurnDownDay(chart, asof)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, day)
}

func (a *API) getBurnDownDays(w http.ResponseWriter, r *http.Request) {
	chartID, ok := burndownChartParam(w, r)
	if !ok {
		return
	}
	chart := a.burndownLoadChart(w, chartID)
	if chart == nil {
		return
	}
	today := time.Now().UTC().Format(burndownDayLayout)
	points, err := a.Store.BurnDownDays(chart, today)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, points)
}
