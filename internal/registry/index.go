package registry

import (
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/unkn0wn-root/resterm/internal/directive"
	"github.com/unkn0wn-root/resterm/internal/files"
	"github.com/unkn0wn-root/resterm/internal/parser"
	"github.com/unkn0wn-root/resterm/internal/restfile"
)

type docSet[T any] struct {
	fs []T
	gs []T
}

func (ds docSet[T]) named(key string, nm func(T) string) (T, bool) {
	if v, ok := findNamed(ds.fs, key, nm); ok {
		return v, true
	}
	return findNamed(ds.gs, key, nm)
}

func (ds docSet[T]) names(nm func(T) string) []string {
	return uniqueNames(nm, ds.fs, ds.gs)
}

func (ds docSet[T]) deflt(df func(T) bool) (T, bool) {
	if v, ok := findDefault(ds.fs, df); ok {
		return v, true
	}
	return findDefault(ds.gs, df)
}

type set[T any] struct {
	mu sync.RWMutex
	by map[string]docSet[T]
	ks []string
	sc func(T) directive.Scope
	nm func(T) string
}

func newSet[T any](sc func(T) directive.Scope, nm func(T) string) *set[T] {
	return &set[T]{
		by: make(map[string]docSet[T]),
		sc: sc,
		nm: nm,
	}
}

func splitByScope[T any](xs []T, sc func(T) directive.Scope) docSet[T] {
	var out docSet[T]
	for _, x := range xs {
		switch sc(x) {
		case directive.ScopeFile:
			out.fs = append(out.fs, x)
		case directive.ScopeGlobal:
			out.gs = append(out.gs, x)
		}
	}
	return out
}

func (s *set[T]) split(xs []T) docSet[T] {
	return splitByScope(xs, s.sc)
}

func (s *set[T]) load(src map[string][]T) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.by = make(map[string]docSet[T], len(src))
	s.ks = s.ks[:0]
	for p, xs := range src {
		ds := s.split(xs)
		if len(ds.fs) == 0 && len(ds.gs) == 0 {
			continue
		}
		s.by[p] = ds
		s.ks = append(s.ks, p)
	}
	sort.Strings(s.ks)
}

func (s *set[T]) sync(p string, xs []T) {
	if p == "" {
		return
	}

	ds := s.split(xs)

	s.mu.Lock()
	defer s.mu.Unlock()

	if len(ds.fs) == 0 && len(ds.gs) == 0 {
		delete(s.by, p)
		s.reindex()
		return
	}

	if _, ok := s.by[p]; !ok {
		s.ks = append(s.ks, p)
		sort.Strings(s.ks)
	}
	s.by[p] = ds
}

func (s *set[T]) drop(p string) {
	if p == "" {
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.by, p)
	s.reindex()
}

func (s *set[T]) reindex() {
	s.ks = s.ks[:0]
	for p := range s.by {
		s.ks = append(s.ks, p)
	}
	sort.Strings(s.ks)
}

func (s *set[T]) layers(p string, xs []T) ([]T, []T) {
	cur := s.split(xs)
	fs := cloneSlice(cur.fs)
	gs := cloneSlice(cur.gs)

	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, k := range s.ks {
		if k == p {
			continue
		}
		gs = append(gs, s.by[k].gs...)
	}
	return fs, gs
}

func (s *set[T]) named(p string, xs []T, n string) (T, bool) {
	key := nameKey(n)
	if v, ok := s.split(xs).named(key, s.nm); ok {
		return v, true
	}

	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, k := range s.ks {
		if k == p {
			continue
		}
		if v, ok := findNamed(s.by[k].gs, key, s.nm); ok {
			return v, true
		}
	}

	var z T
	return z, false
}

// names lists what named can find, in the order named looks.
func (s *set[T]) names(p string, xs []T) []string {
	fs, gs := s.layers(p, xs)
	return uniqueNames(s.nm, fs, gs)
}

func (s *set[T]) deflt(p string, xs []T, df func(T) bool) (T, bool) {
	if v, ok := s.split(xs).deflt(df); ok {
		return v, true
	}

	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, k := range s.ks {
		if k == p {
			continue
		}
		if v, ok := findDefault(s.by[k].gs, df); ok {
			return v, true
		}
	}

	var z T
	return z, false
}

type Index struct {
	mu    sync.RWMutex
	root  string
	rec   bool
	ssh   *set[restfile.SSHProfile]
	auth  *set[restfile.AuthProfile]
	k8s   *set[restfile.K8sProfile]
	patch *set[restfile.PatchProfile]
}

func New() *Index {
	return &Index{
		ssh: newSet(
			func(v restfile.SSHProfile) directive.Scope { return v.Scope },
			sshName,
		),
		auth: newSet(
			func(v restfile.AuthProfile) directive.Scope { return v.Scope },
			authName,
		),
		k8s: newSet(
			func(v restfile.K8sProfile) directive.Scope { return v.Scope },
			k8sName,
		),
		patch: newSet(
			func(v restfile.PatchProfile) directive.Scope { return v.Scope },
			patchName,
		),
	}
}

func (ix *Index) Match(root string, rec bool) bool {
	if ix == nil {
		return false
	}

	root = pathKey(root)

	ix.mu.RLock()
	defer ix.mu.RUnlock()
	return ix.root == root && ix.rec == rec
}

func (ix *Index) Load(root string, rec bool) {
	if ix == nil {
		return
	}

	root = pathKey(root)
	if root == "" {
		ix.reset(root, rec)
		return
	}

	fs, err := files.ListRequests(root, files.ListOptions{Recursive: rec})
	if err != nil {
		ix.reset(root, rec)
		return
	}

	sm := make(map[string][]restfile.SSHProfile, len(fs))
	am := make(map[string][]restfile.AuthProfile, len(fs))
	km := make(map[string][]restfile.K8sProfile, len(fs))
	pm := make(map[string][]restfile.PatchProfile, len(fs))

	for _, f := range fs {
		b, err := os.ReadFile(f.Path)
		if err != nil {
			continue
		}
		doc := parser.Parse(f.Path, b)
		p := pathKey(f.Path)
		sm[p] = doc.SSH
		am[p] = doc.Auth
		km[p] = doc.K8s
		pm[p] = doc.Patches
	}

	ix.ssh.load(sm)
	ix.auth.load(am)
	ix.k8s.load(km)
	ix.patch.load(pm)

	ix.mu.Lock()
	ix.root = root
	ix.rec = rec
	ix.mu.Unlock()
}

func (ix *Index) reset(root string, rec bool) {
	ix.ssh.load(nil)
	ix.auth.load(nil)
	ix.k8s.load(nil)
	ix.patch.load(nil)

	ix.mu.Lock()
	ix.root = root
	ix.rec = rec
	ix.mu.Unlock()
}

func (ix *Index) Sync(doc *restfile.Document) {
	if ix == nil {
		return
	}

	p := docPath(doc)
	if p == "" {
		return
	}

	ix.ssh.sync(p, docSSH(doc))
	ix.auth.sync(p, docAuth(doc))
	ix.k8s.sync(p, docK8s(doc))
	ix.patch.sync(p, docPatch(doc))
}

func (ix *Index) Drop(path string) {
	if ix == nil {
		return
	}

	p := pathKey(path)
	if p == "" {
		return
	}

	ix.ssh.drop(p)
	ix.auth.drop(p)
	ix.k8s.drop(p)
	ix.patch.drop(p)
}

func (ix *Index) SSH(doc *restfile.Document) ([]restfile.SSHProfile, []restfile.SSHProfile) {
	if ix == nil {
		ds := ixSplitSSH(doc)
		return ds.fs, ds.gs
	}
	return ix.ssh.layers(docPath(doc), docSSH(doc))
}

func (ix *Index) K8s(doc *restfile.Document) ([]restfile.K8sProfile, []restfile.K8sProfile) {
	if ix == nil {
		ds := ixSplitK8s(doc)
		return ds.fs, ds.gs
	}
	return ix.k8s.layers(docPath(doc), docK8s(doc))
}

func (ix *Index) Patch(doc *restfile.Document) ([]restfile.PatchProfile, []restfile.PatchProfile) {
	if ix == nil {
		ds := ixSplitPatch(doc)
		return ds.fs, ds.gs
	}
	return ix.patch.layers(docPath(doc), docPatch(doc))
}

// AuthNames lists the names use= can pick from doc. They come in lookup order,
// so each one is the definition use= resolves.
func (ix *Index) AuthNames(doc *restfile.Document) []string {
	if ix == nil {
		return ixSplitAuth(doc).names(authName)
	}
	return ix.auth.names(docPath(doc), docAuth(doc))
}

func (ix *Index) PatchNames(doc *restfile.Document) []string {
	if ix == nil {
		return ixSplitPatch(doc).names(patchName)
	}
	return ix.patch.names(docPath(doc), docPatch(doc))
}

func (ix *Index) SSHNames(doc *restfile.Document) []string {
	if ix == nil {
		return ixSplitSSH(doc).names(sshName)
	}
	return ix.ssh.names(docPath(doc), docSSH(doc))
}

func (ix *Index) K8sNames(doc *restfile.Document) []string {
	if ix == nil {
		return ixSplitK8s(doc).names(k8sName)
	}
	return ix.k8s.names(docPath(doc), docK8s(doc))
}

func (ix *Index) PatchNamed(doc *restfile.Document, name string) (*restfile.PatchProfile, bool) {
	var (
		v  restfile.PatchProfile
		ok bool
	)
	if ix == nil {
		v, ok = ixSplitPatch(doc).named(nameKey(name), patchName)
	} else {
		v, ok = ix.patch.named(docPath(doc), docPatch(doc), name)
	}
	if !ok {
		return nil, false
	}
	return &v, true
}

func (ix *Index) DefaultAuth(doc *restfile.Document) (*restfile.AuthProfile, bool) {
	var (
		v  restfile.AuthProfile
		ok bool
	)
	if ix == nil {
		v, ok = ixSplitAuth(doc).deflt(authDefault)
	} else {
		v, ok = ix.auth.deflt(docPath(doc), docAuth(doc), authDefault)
	}
	if !ok {
		return nil, false
	}
	cp := cloneAuth(v)
	return &cp, true
}

// AuthNamed finds a named auth definition. It checks the document's file
// scope, then its globals, then other files' globals.
func (ix *Index) AuthNamed(doc *restfile.Document, name string) (*restfile.AuthProfile, bool) {
	var (
		v  restfile.AuthProfile
		ok bool
	)
	if ix == nil {
		v, ok = ixSplitAuth(doc).named(nameKey(name), authName)
	} else {
		v, ok = ix.auth.named(docPath(doc), docAuth(doc), name)
	}
	if !ok {
		return nil, false
	}
	cp := cloneAuth(v)
	return &cp, true
}

func cloneAuth(v restfile.AuthProfile) restfile.AuthProfile {
	v.Spec = *v.Spec.Clone()
	if v.Spec.SourcePath == "" {
		v.Spec.SourcePath = v.SourcePath
	}
	return v
}

func cloneSlice[T any](xs []T) []T {
	if len(xs) == 0 {
		return nil
	}
	return append([]T(nil), xs...)
}

func findNamed[T any](xs []T, key string, nm func(T) string) (T, bool) {
	if key == "" {
		var z T
		return z, false
	}
	for _, x := range xs {
		if nameKey(nm(x)) == key {
			return x, true
		}
	}
	var z T
	return z, false
}

// uniqueNames keeps the first of names that differ only in case, since that is
// the one a lookup finds. Unnamed entries are left out.
func uniqueNames[T any](nm func(T) string, groups ...[]T) []string {
	var out []string
	seen := make(map[string]struct{})
	for _, xs := range groups {
		for _, x := range xs {
			key := nameKey(nm(x))
			if _, dup := seen[key]; key == "" || dup {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, nm(x))
		}
	}
	return out
}

func findDefault[T any](xs []T, df func(T) bool) (T, bool) {
	for _, x := range slices.Backward(xs) {
		if df(x) {
			return x, true
		}
	}
	var z T
	return z, false
}

func authName(v restfile.AuthProfile) string { return v.Name }

// A rejected line counts as a default even with a name, since the name can be
// part of what is broken. A request that could have inherited it fails instead
// of going out without auth.
func authDefault(v restfile.AuthProfile) bool {
	return nameKey(v.Name) == "" || v.Spec.Err != nil
}

func patchName(v restfile.PatchProfile) string { return v.Name }

func sshName(v restfile.SSHProfile) string { return v.Name }

func k8sName(v restfile.K8sProfile) string { return v.Name }

func nameKey(v string) string {
	return strings.ToLower(strings.TrimSpace(v))
}

func pathKey(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	v = filepath.Clean(v)
	if abs, err := filepath.Abs(v); err == nil {
		return abs
	}
	return v
}

// A detached document must not replace the definitions of the file at its path.
func docPath(doc *restfile.Document) string {
	if doc == nil || doc.Detached {
		return ""
	}
	return pathKey(doc.Path)
}

func docSSH(doc *restfile.Document) []restfile.SSHProfile {
	if doc == nil {
		return nil
	}
	return doc.SSH
}

func docAuth(doc *restfile.Document) []restfile.AuthProfile {
	if doc == nil {
		return nil
	}
	return doc.Auth
}

func docK8s(doc *restfile.Document) []restfile.K8sProfile {
	if doc == nil {
		return nil
	}
	return doc.K8s
}

func docPatch(doc *restfile.Document) []restfile.PatchProfile {
	if doc == nil {
		return nil
	}
	return doc.Patches
}

func ixSplitSSH(doc *restfile.Document) docSet[restfile.SSHProfile] {
	return splitByScope(
		docSSH(doc),
		func(v restfile.SSHProfile) directive.Scope { return v.Scope },
	)
}

func ixSplitAuth(doc *restfile.Document) docSet[restfile.AuthProfile] {
	return splitByScope(
		docAuth(doc),
		func(v restfile.AuthProfile) directive.Scope { return v.Scope },
	)
}

func ixSplitK8s(doc *restfile.Document) docSet[restfile.K8sProfile] {
	return splitByScope(
		docK8s(doc),
		func(v restfile.K8sProfile) directive.Scope { return v.Scope },
	)
}

func ixSplitPatch(doc *restfile.Document) docSet[restfile.PatchProfile] {
	return splitByScope(
		docPatch(doc),
		func(v restfile.PatchProfile) directive.Scope { return v.Scope },
	)
}
