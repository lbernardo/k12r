package api

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/go-logr/logr"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation/field"

	"github.com/lbernardo/k12r/internal/apitypes"
)

func TestKubeErrorMapping(t *testing.T) {
	s := &Server{cfg: Config{Log: logr.Discard()}}
	gr := schema.GroupResource{Group: "k12r.io", Resource: "users"}
	gk := schema.GroupKind{Group: "k12r.io", Kind: "User"}
	invalid := apierrors.NewInvalid(gk, "x", field.ErrorList{field.Required(field.NewPath("spec", "email"), "email is required")})

	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{apierrors.NewNotFound(gr, "x"), 404, "not_found"},
		{apierrors.NewAlreadyExists(gr, "x"), 409, "already_exists"},
		{apierrors.NewConflict(gr, "x", errors.New("changed")), 409, "conflict"},
		{invalid, 422, "invalid"},
		{errors.New("boom"), 500, "internal"},
	} {
		rec := httptest.NewRecorder()
		s.kubeError(rec, tc.err, "users", "x")
		var body apitypes.Error
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if rec.Code != tc.status || body.Code != tc.code {
			t.Errorf("%v: %d %q, want %d %q", tc.err, rec.Code, body.Code, tc.status, tc.code)
		}
	}

	rec := httptest.NewRecorder()
	s.kubeError(rec, invalid, "users", "x")
	var body struct {
		Details struct {
			Causes []map[string]string `json:"causes"`
		} `json:"details"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if len(body.Details.Causes) != 1 || body.Details.Causes[0]["field"] != "spec.email" {
		t.Fatalf("causes = %+v", body.Details.Causes)
	}
}
