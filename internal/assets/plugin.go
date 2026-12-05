// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package assets binds in-process OpenCode JavaScript to the selected binary.
package assets

import (
	"errors"
	"github.com/ayode-institute/klipspringer/owned"
	"github.com/ayode-institute/klipspringer/plugin"
	"net/url"
	"path/filepath"
)

var files = plugin.Files

func Materialize(root string) (string, error) {
	d, e := owned.OpenDirectory(root)
	if e != nil {
		return "", e
	}
	defer d.Close()
	child, e := d.CreateChild("capture-plugin")
	if e != nil {
		return "", e
	}
	defer child.Close()
	for _, name := range []string{"server.mjs", "package.json"} {
		b, e := files.ReadFile(name)
		if e != nil {
			return "", e
		}
		if e = child.Atomic(name, b); e != nil {
			return "", e
		}
	}
	u := url.URL{Scheme: "file", Path: filepath.Join(root, "capture-plugin")}
	return u.String(), nil
}

type Installation struct {
	URL           string
	parent, child *owned.Directory
}

func Install(root string) (*Installation, error) {
	parent, e := owned.OpenDirectory(root)
	if e != nil {
		return nil, e
	}
	child, e := parent.CreateChild("capture-plugin")
	if e != nil {
		parent.Close()
		return nil, e
	}
	result := &Installation{parent: parent, child: child}
	for _, name := range []string{"server.mjs", "package.json"} {
		b, e := files.ReadFile(name)
		if e == nil {
			e = child.Atomic(name, b)
		}
		if e != nil {
			result.Close()
			return nil, e
		}
	}
	u := url.URL{Scheme: "file", Path: filepath.Join(root, "capture-plugin")}
	result.URL = u.String()
	return result, nil
}
func (i *Installation) Close() error {
	if i.parent == nil {
		return nil
	}
	e := i.child.Verify()
	if e == nil {
		e = errors.Join(i.child.Remove("server.mjs"), i.child.Remove("package.json"))
	}
	if e == nil {
		e = i.parent.Remove("capture-plugin")
	}
	e = errors.Join(e, i.child.Close(), i.parent.Close())
	i.parent = nil
	i.child = nil
	return e
}

// Release closes ownership descriptors while preserving assets for a surviving
// external runtime. Their exact path is retained in the capture resource event.
func (i *Installation) Release() error {
	if i.parent == nil {
		return nil
	}
	e := errors.Join(i.child.Close(), i.parent.Close())
	i.parent = nil
	i.child = nil
	return e
}
