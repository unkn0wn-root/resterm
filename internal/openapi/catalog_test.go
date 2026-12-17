package openapi

import (
	"testing"

	"github.com/unkn0wn-root/resterm/internal/openapi/model"
)

func TestBuildCatalogAndSplitByTag(t *testing.T) {
	t.Parallel()

	spec := &model.Spec{
		Title: "Store",
		Tags: []model.Tag{
			{Name: "Orders", Description: "Order lifecycle"},
			{Name: "Users", Description: "User management"},
		},
		Operations: []model.Operation{
			{ID: "getOrder", Method: model.MethodGet, Path: "/orders/{id}", Tags: []string{"Orders", "Users"}},
			{ID: "listUsers", Method: model.MethodGet, Path: "/users", Tags: []string{"Users"}},
			{ID: "evilTag", Method: model.MethodGet, Path: "/x", Tags: []string{"../../etc/passwd"}},
			{ID: "collide1", Method: model.MethodGet, Path: "/c1", Tags: []string{"User Auth"}},
			{ID: "collide2", Method: model.MethodGet, Path: "/c2", Tags: []string{"user-auth"}},
			{ID: "collide3", Method: model.MethodGet, Path: "/c3", Tags: []string{"user-auth-2"}},
			{ID: "ping", Method: model.MethodGet, Path: "/ping"},
		},
	}

	cat := BuildCatalog(spec, OperationFilter{})
	if cat.TotalOperations != 7 {
		t.Fatalf("TotalOperations = %d, want 7", cat.TotalOperations)
	}
	if len(cat.Groups) != 7 {
		t.Fatalf("expected 7 groups, got %d", len(cat.Groups))
	}
	if cat.Groups[0].Name != "Orders" || cat.Groups[0].Description != "Order lifecycle" {
		t.Fatalf("expected Orders first, got %#v", cat.Groups[0])
	}
	if len(cat.Groups[1].Operations) != 2 {
		t.Fatalf("expected Users group to show 2 ops for browsing, got %d", len(cat.Groups[1].Operations))
	}
	if cat.Groups[len(cat.Groups)-1].Name != untaggedGroupName {
		t.Fatalf("expected Untagged last, got %q", cat.Groups[len(cat.Groups)-1].Name)
	}

	slices := splitByTag(spec)
	totalSplitOps := 0
	seenNames := make(map[string]bool)
	for _, s := range slices {
		totalSplitOps += len(s.Operations)
		if seenNames[s.Filename] {
			t.Fatalf("duplicate split filename: %s", s.Filename)
		}
		seenNames[s.Filename] = true
	}
	if !seenNames["etc-passwd.http"] {
		t.Fatalf("traversal tag was not sanitized to etc-passwd.http: %#v", seenNames)
	}
	if totalSplitOps != 7 {
		t.Fatalf("expected 7 total ops across split files, got %d", totalSplitOps)
	}
	if !seenNames["user-auth.http"] || !seenNames["user-auth-2.http"] || !seenNames["user-auth-2-2.http"] {
		t.Fatalf("expected 3-way collision disambiguation, got %#v", seenNames)
	}
}

func TestUntaggedTagIsOneGroup(t *testing.T) {
	for _, tag := range []string{"Untagged", "untagged", "UNTAGGED"} {
		t.Run(tag, func(t *testing.T) {
			spec := &model.Spec{
				Operations: []model.Operation{
					{ID: "a", Method: model.MethodGet, Path: "/a", Tags: []string{tag}},
					{ID: "b", Method: model.MethodGet, Path: "/b"},
					{ID: "c", Method: model.MethodGet, Path: "/c", Tags: []string{"pets"}},
					{ID: "d", Method: model.MethodGet, Path: "/d", Tags: []string{" "}},
				},
			}
			cat := BuildCatalog(spec, OperationFilter{})
			if len(cat.Groups) != 2 || len(cat.GroupOperations(tag)) != 3 {
				t.Fatalf("groups = %+v, want pets and one %s group of 3", cat.Groups, tag)
			}
			if ops := cat.GroupOperations(untaggedGroupName); tag != untaggedGroupName && ops != nil {
				t.Fatalf("a second %s group holds %d operations", untaggedGroupName, len(ops))
			}
			files := splitByTag(spec)
			if len(files) != 2 || files[1].Filename != "untagged.http" || len(files[1].Operations) != 3 {
				t.Fatalf("split = %+v, want pets.http and untagged.http with 3 operations", files)
			}
		})
	}
}
