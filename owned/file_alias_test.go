// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package owned

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOwnedFileRefusesHardlinkAndPublicFileBeforeWrite(t *testing.T) {
	for _, kind := range []string{"hardlink", "public"} {
		t.Run(kind, func(t *testing.T) {
			base := t.TempDir()
			root := filepath.Join(base, "owned")
			if err := os.Mkdir(root, 0700); err != nil {
				t.Fatal(err)
			}
			outside := filepath.Join(base, "outside")
			if err := os.WriteFile(outside, []byte("original"), 0600); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(root, "journal")
			if kind == "hardlink" {
				if err := os.Link(outside, path); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(path, []byte("original"), 0644); err != nil {
				t.Fatal(err)
			}
			d, err := OpenDirectory(root)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			f, err := d.OpenFile("journal", os.O_WRONLY|os.O_APPEND)
			if err == nil {
				f.Write([]byte("changed"))
				f.Close()
				t.Error("unowned file admitted for append")
			}
			if f, err = d.Lock("journal"); err == nil {
				f.Close()
				t.Error("unowned lock admitted")
			}
			body, err := os.ReadFile(outside)
			if err != nil || string(body) != "original" {
				t.Errorf("outside file changed: %q %v", body, err)
			}
		})
	}
}
func TestOwnedPrivateSingleLinkFileRemainsUsable(t *testing.T) {
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	d, err := OpenDirectory(root)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	f, err := d.OpenFile("journal", os.O_CREATE|os.O_WRONLY|os.O_APPEND)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.Write([]byte("ok")); err != nil {
		t.Fatal(err)
	}
	f.Close()
	f, err = d.OpenFile("journal", os.O_RDONLY)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
}

func TestOwnedOpenNeverTruncatesBeforeOwnershipCheck(t *testing.T) {
	root := t.TempDir()
	if e := os.Chmod(root, 0700); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(root, "retained")
	if e := os.WriteFile(path, []byte("retained"), 0600); e != nil {
		t.Fatal(e)
	}
	d, e := OpenDirectory(root)
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	if f, e := d.OpenFile("retained", os.O_WRONLY|os.O_TRUNC); e == nil {
		f.Close()
		t.Error("truncation admitted")
	}
	body, e := os.ReadFile(path)
	if e != nil || string(body) != "retained" {
		t.Fatal("retained bytes changed", string(body), e)
	}
}
