// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/Serraniel/nepfleet/internal/fleet"
	"github.com/Serraniel/nepfleet/internal/lock"
	"github.com/Serraniel/nepfleet/internal/notify"
	"github.com/Serraniel/nepfleet/internal/template"
)

// templateUpdate is a newer version of a stack's template in its source.
type templateUpdate struct {
	from, to  string
	sameMajor bool
	// tooNew: this NepFleet can't run it. The stack stays where it is.
	tooNew *template.NeedsNewerError
	// tpl is the newer version, when this NepFleet can load it.
	tpl *template.Template
	// revision: the same version (from == to) with other files at this
	// source commit, such as an image updated within its track.
	revision string
}

// rolledBack reports whether the newest change to the stack's directory, not
// counting the records of applies, is a rollback (nepfleet rollback, or the
// API's): its template stays where the rollback put it until a person
// changes the stack again. Git says so; NepFleet keeps no state of its own.
func rolledBack(e *env, s *fleet.Stack) bool {
	out, err := gitOut(e.fleet.Dir, "log", "-n20", "--format=%s", "--", relTo(e.fleet.Dir, s.Dir))
	if err != nil {
		return false
	}
	record := fmt.Sprintf("chore(%s): record the apply", s.Metadata.Name)
	for subject := range strings.SplitSeq(out, "\n") {
		subject = strings.TrimSpace(subject)
		if subject == "" || subject == record {
			continue
		}
		return strings.HasPrefix(subject, fmt.Sprintf("revert(%s): ", s.Metadata.Name))
	}
	return false
}

// newerRevision finds the source's current commit when the stack's template
// files changed there without a new version: what template authors and
// Dependabot do for an image within its track. None (nil) otherwise.
func (e *env) newerRevision(s *fleet.Stack) (*templateUpdate, error) {
	ref := s.Spec.Template
	l, err := lock.Load(s.Dir)
	if err != nil || l.Template == nil || l.Template.Source != ref.Source {
		return nil, nil //nolint:nilerr // no pin to move (yet): the next apply writes one
	}
	commit, err := e.resolver.Revised(*ref, l.Template.Commit)
	if err != nil || commit == "" {
		return nil, err
	}
	tpl, _, err := e.resolver.Template(*ref)
	if err != nil {
		// Another version (or none this NepFleet can load) at that
		// commit: newerTemplate's business.
		return nil, nil //nolint:nilerr // see above
	}
	return &templateUpdate{from: ref.Version, to: ref.Version, sameMajor: true, tpl: tpl, revision: commit}, nil
}

// newerTemplate finds a newer version of the stack's template in its
// source, as the source is now. None (nil) for a plain stack, an unpinned
// one, or one already at the newest.
func (e *env) newerTemplate(s *fleet.Stack) (*templateUpdate, error) {
	ref := s.Spec.Template
	if ref == nil || ref.Version == "" {
		return nil, nil
	}
	now := *ref
	now.Version = "" // whatever the source has
	tpl, _, err := e.resolver.Template(now)
	var nn *template.NeedsNewerError
	if errors.As(err, &nn) {
		// Only a newer version than the stack's is an update it misses.
		if newer, same, verr := template.NewerWithinMajor(ref.Version, nn.Version); verr == nil && newer {
			return &templateUpdate{from: ref.Version, to: nn.Version, sameMajor: same, tooNew: nn}, nil
		}
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	newer, same, err := template.NewerWithinMajor(ref.Version, tpl.Spec.Version)
	if err != nil || !newer {
		return nil, err
	}
	return &templateUpdate{from: ref.Version, to: tpl.Spec.Version, sameMajor: same, tpl: tpl}, nil
}

// missingInputs are the labels of the inputs tpl requires that s doesn't set
// and that have no default: a stack moved to tpl couldn't be planned.
func missingInputs(e *env, s *fleet.Stack, tpl *template.Template) ([]string, error) {
	ins, err := stackInputsOf(e, s, tpl)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, in := range ins {
		if in.Missing {
			out = append(out, inputLabel(in))
		}
	}
	return out, nil
}

// ownTooNew is err's NeedsNewerError when it is about the stack's own
// template, not one of another stack it takes values from.
func ownTooNew(s *fleet.Stack, err error) *template.NeedsNewerError {
	var nn *template.NeedsNewerError
	if ref := s.Spec.Template; ref != nil && errors.As(err, &nn) && nn.Name == ref.Name {
		return nn
	}
	return nil
}

// tooOldOnce says that this NepFleet is too old for a template version, once
// per template version (and NepFleet version): not per stack that uses it,
// nor per check, also across restarts. Stacks keep the version they have.
func (e *env) tooOldOnce(source string, nn *template.NeedsNewerError, log io.Writer) {
	msg := nn.Error()
	first, err := notifiedOnce(e.stateDir, "template:"+source+"/"+nn.Name, msg)
	if err != nil {
		fmt.Fprintf(log, "⚠ %v\n", err)
	}
	if !first {
		return
	}
	fmt.Fprintln(log, msg)
	n, err := e.notifier()
	if err != nil {
		n = nil
	}
	e.emit(n, log, notify.Event{Name: "update.available", Severity: notify.Info,
		Title: strings.TrimSpace(nn.Name+" "+nn.Version) + " needs a newer NepFleet", Message: msg})
}

// moveTemplate pins the stack to template version to in its stack.yaml,
// keeping its comments, and commits that as author. Applying it is the
// caller's: with the template's image updates, which a new template version
// may need (an image rebuilt under the same tag with what it uses).
func (e *env) moveTemplate(s *fleet.Stack, u *templateUpdate, author string) error {
	path := filepath.Join(s.Dir, "stack.yaml")
	raw, err := os.ReadFile(path) //nolint:gosec // the fleet repository's own file
	if err != nil {
		return err
	}
	out, err := setTemplateVersion(raw, u.to)
	if err != nil {
		return fmt.Errorf("%s: %w", s.Metadata.Name, err)
	}
	if err := os.WriteFile(path, out, 0o600); err != nil {
		return err
	}
	rel := relTo(e.fleet.Dir, path)
	if _, err := gitOut(e.fleet.Dir, "add", "--", rel); err != nil {
		return err
	}
	msg := fmt.Sprintf("chore(%s): template %s %s → %s", s.Metadata.Name, s.Spec.Template.Name, u.from, u.to)
	return commitAs(e.fleet.Dir, apiAuthor(author), msg, rel)
}

// setTemplateVersion sets spec.template.version in a stack.yaml, keeping its
// comments.
func setTemplateVersion(raw []byte, version string) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return nil, errors.New("stack.yaml is empty")
	}
	spec, err := mappingChild(doc.Content[0], "spec", yaml.MappingNode)
	if err != nil {
		return nil, err
	}
	tpl, err := mappingChild(spec, "template", yaml.MappingNode)
	if err != nil {
		return nil, err
	}
	v := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: version}
	set := false
	for i := 0; i+1 < len(tpl.Content); i += 2 {
		if tpl.Content[i].Value == "version" {
			tpl.Content[i+1] = v
			set = true
		}
	}
	if !set {
		tpl.Content = append(tpl.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: "version"}, v)
	}
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, err
	}
	return b.Bytes(), enc.Close()
}
