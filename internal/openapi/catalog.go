package openapi

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/unkn0wn-root/resterm/internal/openapi/model"
)

const (
	untaggedGroupName = "Untagged"
	untaggedSlug      = "untagged"
	fallbackTagSlug   = "tag"
)

type Catalog struct {
	Spec            *model.Spec
	Groups          []TagGroup
	TotalOperations int
}

type TagGroup struct {
	Name        string
	Description string
	Operations  []model.Operation
}

type tagSlice struct {
	Filename   string
	Operations []model.Operation
}

func (c Catalog) GroupOperations(tag string) []model.Operation {
	for _, grp := range c.Groups {
		if grp.Name == tag {
			return grp.Operations
		}
	}
	return nil
}

func (c Catalog) UniqueOperations() []model.Operation {
	seen := make(OperationSet, c.TotalOperations)
	out := make([]model.Operation, 0, c.TotalOperations)
	for _, grp := range c.Groups {
		for _, op := range grp.Operations {
			if seen.Has(op) {
				continue
			}
			seen.Add(op)
			out = append(out, op)
		}
	}
	return out
}

// BuildCatalog groups operations matching filter by tag. An operation shows under every tag it has.
func BuildCatalog(spec *model.Spec, filter OperationFilter) Catalog {
	cat := Catalog{Spec: spec}
	if spec == nil {
		return cat
	}

	ops := filter.apply(spec).Operations
	cat.TotalOperations = len(ops)
	tagOrder, tagDesc := declaredTagOrder(spec)
	names, groups, untagged := groupByTag(ops, tagOrder, false)
	cat.Groups = make([]TagGroup, 0, len(names)+1)
	for _, name := range names {
		cat.Groups = append(cat.Groups, TagGroup{
			Name:        name,
			Description: tagDesc[strings.ToLower(name)],
			Operations:  groups[name],
		})
	}
	if len(untagged) > 0 {
		cat.Groups = append(cat.Groups, TagGroup{
			Name:       untaggedGroupName,
			Operations: untagged,
		})
	}
	return cat
}

// splitByTag puts each operation in the file of its first tag only, so no operation is written twice.
func splitByTag(spec *model.Spec) []tagSlice {
	tagOrder, _ := declaredTagOrder(spec)
	names, groups, untagged := groupByTag(spec.Operations, tagOrder, true)
	out := make([]tagSlice, 0, len(names)+1)
	seenSlugs := make(map[string]struct{}, len(names)+1)

	appendSlice := func(ops []model.Operation, baseSlug string) {
		slug := uniqueTagSlug(baseSlug, seenSlugs)
		out = append(out, tagSlice{
			Filename:   slug + httpFileExt,
			Operations: ops,
		})
	}

	for _, name := range names {
		appendSlice(groups[name], sanitizeTagSlug(name))
	}
	if len(untagged) > 0 {
		appendSlice(untagged, untaggedSlug)
	}
	return out
}

func groupByTag(
	ops []model.Operation,
	tagOrder []string,
	firstOnly bool,
) (names []string, groups map[string][]model.Operation, untagged []model.Operation) {
	groups = make(map[string][]model.Operation)
	for _, op := range ops {
		var seen []string
		for _, raw := range op.Tags {
			tag := strings.TrimSpace(raw)
			low := strings.ToLower(tag)
			if tag == "" || slices.Contains(seen, low) {
				continue
			}
			seen = append(seen, low)
			canon := canonicalTagName(tag, tagOrder)
			groups[canon] = append(groups[canon], op)
			if firstOnly {
				break
			}
		}
		if len(seen) == 0 {
			untagged = append(untagged, op)
		}
	}
	names = orderedTagNames(groups, tagOrder)
	// Groups are found by name, so a real tag named Untagged takes the
	// untagged operations rather than sit beside a second group of that name.
	i := slices.IndexFunc(names, func(name string) bool { return strings.EqualFold(name, untaggedGroupName) })
	if i >= 0 {
		groups[names[i]] = append(groups[names[i]], untagged...)
		untagged = nil
	}
	return names, groups, untagged
}

func declaredTagOrder(spec *model.Spec) ([]string, map[string]string) {
	if len(spec.Tags) == 0 {
		return nil, nil
	}
	order := make([]string, 0, len(spec.Tags))
	desc := make(map[string]string, len(spec.Tags))
	for _, t := range spec.Tags {
		low := strings.ToLower(t.Name)
		if _, exists := desc[low]; exists {
			continue
		}
		order = append(order, t.Name)
		desc[low] = t.Description
	}
	return order, desc
}

func canonicalTagName(tag string, declared []string) string {
	for _, d := range declared {
		if strings.EqualFold(d, tag) {
			return d
		}
	}
	return tag
}

func orderedTagNames(buckets map[string][]model.Operation, declared []string) []string {
	var out []string
	seen := make(map[string]struct{}, len(buckets))
	for _, name := range declared {
		if len(buckets[name]) == 0 {
			continue
		}
		out = append(out, name)
		seen[name] = struct{}{}
	}
	var extra []string
	for name := range buckets {
		if _, ok := seen[name]; ok {
			continue
		}
		extra = append(extra, name)
	}
	slices.SortFunc(extra, func(a, b string) int {
		if c := cmp.Compare(strings.ToLower(a), strings.ToLower(b)); c != 0 {
			return c
		}
		return cmp.Compare(a, b)
	})
	return append(out, extra...)
}

func sanitizeTagSlug(tag string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(tag)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastDash = false
		case unicode.IsSpace(r) || r == '-' || r == '_' || r == '/' || r == '\\' || r == '.':
			if b.Len() > 0 && !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	slug := strings.Trim(b.String(), "-")
	if slug == "" {
		return fallbackTagSlug
	}
	return slug
}

func uniqueTagSlug(base string, seen map[string]struct{}) string {
	if _, exists := seen[base]; !exists {
		seen[base] = struct{}{}
		return base
	}
	for n := 2; ; n++ {
		cand := fmt.Sprintf("%s-%d", base, n)
		if _, exists := seen[cand]; !exists {
			seen[cand] = struct{}{}
			return cand
		}
	}
}
