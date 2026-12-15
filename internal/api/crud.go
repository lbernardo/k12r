package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/lbernardo/k12r/internal/apitypes"
	"github.com/lbernardo/k12r/internal/audit"
	"github.com/lbernardo/k12r/internal/auth"
)

// +kubebuilder:rbac:groups=k12r.io,resources=users;groups;rolepermissions;clusters,verbs=get;list;watch;create;update;patch;delete

// kind describes a k12r CRD served by the generic CRUD handlers.
type kind struct {
	resource  string // URL segment and audit resource, e.g. "groups"
	newObject func() client.Object
	newList   func() client.ObjectList
	// copySpec copies the editable part (spec) of src into dst.
	copySpec func(dst, src client.Object)
	// check refuses a write; old is nil on create and updated is nil on delete.
	check func(ctx context.Context, id *auth.Identity, old, updated client.Object) *apiError
	// afterWrite runs after a successful write, with the same nil rules as check.
	afterWrite func(r *http.Request, id *auth.Identity, old, updated client.Object)
}

func (k kind) runCheck(ctx context.Context, id *auth.Identity, old, updated client.Object) *apiError {
	if k.check == nil {
		return nil
	}
	return k.check(ctx, id, old, updated)
}

func (k kind) runAfterWrite(r *http.Request, id *auth.Identity, old, updated client.Object) {
	if k.afterWrite != nil {
		k.afterWrite(r, id, old, updated)
	}
}

// apiError is an error response decided by a handler.
type apiError struct {
	status  int
	code    string
	message string
}

func (e *apiError) write(w http.ResponseWriter) { writeError(w, e.status, e.code, e.message) }

type objectList struct {
	Items []client.Object `json:"items"`
}

// registerKind serves list (optional), get, create, update and delete.
func (s *Server) registerKind(k kind, withList bool) {
	base := "/api/v1/" + k.resource
	if withList {
		s.mux.HandleFunc("GET "+base, s.reader(s.listObjects(k)))
	}
	s.mux.HandleFunc("GET "+base+"/{name}", s.reader(s.getObject(k)))
	s.mux.HandleFunc("POST "+base, s.admin(s.createObject(k)))
	s.mux.HandleFunc("PUT "+base+"/{name}", s.admin(s.updateObject(k)))
	s.mux.HandleFunc("DELETE "+base+"/{name}", s.admin(s.deleteObject(k)))
}

// clean drops what the web UI never needs.
func clean(obj client.Object) client.Object {
	obj.SetManagedFields(nil)
	return obj
}

func (s *Server) listObjects(k kind) identityHandler {
	return func(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
		l := k.newList()
		if err := s.cfg.Client.List(r.Context(), l); err != nil {
			s.kubeError(w, err, k.resource, "")
			return
		}
		raw, err := meta.ExtractList(l)
		if err != nil {
			s.kubeError(w, err, k.resource, "")
			return
		}
		items := make([]client.Object, 0, len(raw))
		for _, o := range raw {
			items = append(items, clean(o.(client.Object)))
		}
		slices.SortFunc(items, func(a, b client.Object) int { return strings.Compare(a.GetName(), b.GetName()) })
		writeJSON(w, http.StatusOK, objectList{Items: items})
	}
}

func (s *Server) getObject(k kind) identityHandler {
	return func(w http.ResponseWriter, r *http.Request, _ *auth.Identity) {
		name := r.PathValue("name")
		obj := k.newObject()
		if err := s.cfg.Client.Get(r.Context(), client.ObjectKey{Name: name}, obj); err != nil {
			s.kubeError(w, err, k.resource, name)
			return
		}
		writeJSON(w, http.StatusOK, clean(obj))
	}
}

func (s *Server) createObject(k kind) identityHandler {
	return func(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
		in := k.newObject()
		if !readJSON(w, r, in) {
			return
		}
		if in.GetName() == "" {
			writeError(w, http.StatusUnprocessableEntity, "invalid", "metadata.name is required")
			return
		}
		obj := k.newObject()
		obj.SetName(in.GetName())
		obj.SetLabels(in.GetLabels())
		k.copySpec(obj, in)
		if e := k.runCheck(r.Context(), id, nil, obj); e != nil {
			e.write(w)
			return
		}
		if err := s.cfg.Client.Create(r.Context(), obj); err != nil {
			s.kubeError(w, err, k.resource, obj.GetName())
			return
		}
		s.recordCRD(r, id, audit.TypeCRDCreate, k.resource, obj.GetName(), http.StatusCreated)
		k.runAfterWrite(r, id, nil, obj)
		writeJSON(w, http.StatusCreated, clean(obj))
	}
}

func (s *Server) updateObject(k kind) identityHandler {
	return func(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
		name := r.PathValue("name")
		in := k.newObject()
		if !readJSON(w, r, in) {
			return
		}
		if in.GetName() != "" && in.GetName() != name {
			writeError(w, http.StatusBadRequest, "name_mismatch", "metadata.name does not match the URL")
			return
		}
		if in.GetResourceVersion() == "" {
			writeError(w, http.StatusBadRequest, "resource_version_required",
				"metadata.resourceVersion is required so concurrent changes are not overwritten")
			return
		}
		old := k.newObject()
		if err := s.cfg.Client.Get(r.Context(), client.ObjectKey{Name: name}, old); err != nil {
			s.kubeError(w, err, k.resource, name)
			return
		}
		updated := old.DeepCopyObject().(client.Object)
		updated.SetLabels(in.GetLabels())
		updated.SetResourceVersion(in.GetResourceVersion())
		k.copySpec(updated, in)
		if e := k.runCheck(r.Context(), id, old, updated); e != nil {
			e.write(w)
			return
		}
		if err := s.cfg.Client.Update(r.Context(), updated); err != nil {
			s.kubeError(w, err, k.resource, name)
			return
		}
		s.recordCRD(r, id, audit.TypeCRDUpdate, k.resource, name, http.StatusOK)
		k.runAfterWrite(r, id, old, updated)
		writeJSON(w, http.StatusOK, clean(updated))
	}
}

func (s *Server) deleteObject(k kind) identityHandler {
	return func(w http.ResponseWriter, r *http.Request, id *auth.Identity) {
		name := r.PathValue("name")
		old := k.newObject()
		if err := s.cfg.Client.Get(r.Context(), client.ObjectKey{Name: name}, old); err != nil {
			s.kubeError(w, err, k.resource, name)
			return
		}
		if e := k.runCheck(r.Context(), id, old, nil); e != nil {
			e.write(w)
			return
		}
		var opts []client.DeleteOption
		if rv := r.URL.Query().Get("resourceVersion"); rv != "" {
			opts = append(opts, client.Preconditions{ResourceVersion: &rv})
		}
		if err := s.cfg.Client.Delete(r.Context(), old, opts...); err != nil {
			s.kubeError(w, err, k.resource, name)
			return
		}
		s.recordCRD(r, id, audit.TypeCRDDelete, k.resource, name, http.StatusNoContent)
		k.runAfterWrite(r, id, old, nil)
		w.WriteHeader(http.StatusNoContent)
	}
}

// recordCRD audits a write; resource and name go to their own columns so the
// audit log can be filtered by them.
func (s *Server) recordCRD(r *http.Request, id *auth.Identity, typ, resource, name string, status int) {
	s.cfg.Audit.Record(audit.Event{
		Time: s.cfg.Now(), Type: typ, Username: id.User.Name, Resource: resource, Name: name,
		StatusCode: status, SourceIP: audit.SourceIP(r), UserAgent: r.UserAgent(),
		Details: map[string]any{detailMethod: string(id.Method)},
	})
}

// kubeError maps an apiserver error to the API error format.
func (s *Server) kubeError(w http.ResponseWriter, err error, resource, name string) {
	what := strings.TrimSpace(resource + " " + name)
	switch {
	case apierrors.IsNotFound(err):
		writeError(w, http.StatusNotFound, "not_found", what+" not found")
	case apierrors.IsAlreadyExists(err):
		writeError(w, http.StatusConflict, "already_exists", what+" already exists")
	case apierrors.IsConflict(err):
		writeError(w, http.StatusConflict, "conflict", what+" was changed by someone else; reload and try again")
	case apierrors.IsInvalid(err), apierrors.IsBadRequest(err):
		causes := []map[string]string{}
		var st apierrors.APIStatus
		if errors.As(err, &st) && st.Status().Details != nil {
			for _, c := range st.Status().Details.Causes {
				causes = append(causes, map[string]string{"field": c.Field, "message": c.Message})
			}
		}
		writeJSON(w, http.StatusUnprocessableEntity, apitypes.Error{
			Code: "invalid", Message: err.Error(), Details: map[string]any{"causes": causes},
		})
	default:
		s.cfg.Log.Error(err, "Failed to access Kubernetes object", "resource", resource, "name", name)
		writeError(w, http.StatusInternalServerError, "internal", "the Kubernetes API request failed")
	}
}

// Audit event detail keys shared by several handlers.
const (
	detailMethod = "method"
	detailTarget = "target"
)
