package server_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
)

// A change made through the site is logged under the signed-in person, with their address
// and the request; the administrator reads it at /data-changes.
func TestDataChangeThroughTheSite(t *testing.T) {
	e := setup(t)
	a := asAdmin(t, e)
	ctx := context.Background()

	var ref idOnly
	a.ok("POST", "/references/doc-types/", map[string]any{"code": "DC", "name": name("Log test")}, &ref)

	var admin int64
	e.pool.QueryRow(ctx, `select id from employee where lower(login) = lower($1)`, e.login).Scan(&admin)
	var source, request, ip string
	var actor *int64
	err := e.pool.QueryRow(ctx, `
		select source, request, ip, actor_id from data_change
		 where table_name = 'reference_item' and row_id = $1 and op = 'INSERT'`, fmt.Sprint(ref.ID)).
		Scan(&source, &request, &ip, &actor)
	if err != nil {
		t.Fatal(err)
	}
	if source != "APP" || actor == nil || *actor != admin || request != "POST /api/v1/references/doc-types/" || ip == "" {
		t.Errorf("logged as source=%s actor=%v request=%q ip=%q, want APP, %d, the POST", source, actor, request, ip, admin)
	}

	var list []struct {
		Table  string          `json:"table"`
		Op     string          `json:"op"`
		Actor  *string         `json:"actor"`
		NewRow json.RawMessage `json:"newRow"`
	}
	a.ok("GET", fmt.Sprintf("/data-changes?table=reference_item&rowId=%d", ref.ID), nil, &list)
	if len(list) != 1 || list[0].Op != "INSERT" || list[0].Actor == nil || *list[0].Actor != "Test Admin" {
		t.Errorf("/data-changes: %+v", list)
	}

	signInAs(t, e, e.login, "") // sessions are not part of the log
	var tables []string
	a.ok("GET", "/data-changes/tables", nil, &tables)
	for _, tb := range tables {
		if tb == "auth_session" {
			t.Error("auth_session is in the data_change log")
		}
	}
}
