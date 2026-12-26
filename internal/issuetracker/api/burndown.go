package api

import "net/http"

// Burndown chart definition and day routes. Bodies are filled in by the
// follow-up implementation task; these declarations keep the API package and
// the route group in place.

func (a *API) listBurnDownCharts(w http.ResponseWriter, r *http.Request) {}

func (a *API) createBurnDownChart(w http.ResponseWriter, r *http.Request) {}

func (a *API) updateBurndownChart(w http.ResponseWriter, r *http.Request) {}

func (a *API) deleteBurndownChart(w http.ResponseWriter, r *http.Request) {}

func (a *API) getBurnDown(w http.ResponseWriter, r *http.Request) {}

func (a *API) getBurnDownDays(w http.ResponseWriter, r *http.Request) {}
