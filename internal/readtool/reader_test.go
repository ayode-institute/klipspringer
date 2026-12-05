// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package readtool

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fixture(t *testing.T, content string) (*Reader, string) {
	t.Helper()
	root := t.TempDir()
	path := filepath.Join(root, "source.txt")
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	r, err := New(Policy{Version: 1, Root: root, OriginalHome: t.TempDir(), ProtectedRoots: []string{}, Rules: []Rule{}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r, path
}
func sourceText(page Response) string { _, body, _ := strings.Cut(page.Text, "\n--\n"); return body }

func TestOriginalLongLineContinuations(t *testing.T) {
	text := strings.Repeat("😀é", 40000) + "\r"
	r, path := fixture(t, text+"\nnext\n")
	q := Request{Path: path, Offset: 1, Limit: 1}
	var pieces strings.Builder
	pages := 0
	for {
		page, err := r.Read(context.Background(), q)
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Text) > MaxPageBytes {
			t.Fatal("unbounded page")
		}
		for _, record := range strings.Split(strings.TrimSuffix(sourceText(page), "\n"), "\n") {
			_, piece, ok := strings.Cut(record, ": ")
			if !ok {
				t.Fatal("missing source segment")
			}
			pieces.WriteString(piece)
		}
		pages++
		if page.Metadata.Next == nil || page.Metadata.Next.Line != 1 {
			break
		}
		q.Part = page.Metadata.Next.Part
		if pages > 100 {
			t.Fatal("no forward progress")
		}
	}
	if pages < 2 || pieces.String() != text {
		t.Fatal("continuations lost original Unicode/CR bytes")
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 || entries[0].Name() != "source.txt" {
		t.Fatal("reader created a replacement file")
	}
}

func TestMultiMegabyteLineFirstMiddleTail(t *testing.T) {
	text := strings.Repeat("a", 5<<20) + "tail"
	r, path := fixture(t, text)
	parts := (len(text) + segmentUnits - 1) / segmentUnits
	for _, part := range []int{1, parts / 2, parts} {
		page, err := r.Read(context.Background(), Request{Path: path, Offset: 1, Limit: 1, Part: part})
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Text) > MaxPageBytes || page.Metadata.Parts[0].Part != part {
			t.Fatal("page bound or requested continuation changed")
		}
		if part == parts && (!strings.Contains(page.Text, "tail") || page.Metadata.Next != nil) {
			t.Fatal("tail unreachable")
		}
	}
}

func TestExactExternalGrantAndGeneration(t *testing.T) {
	root, external := t.TempDir(), t.TempDir()
	path := filepath.Join(external, "evidence.jsonl")
	data := []byte(strings.Repeat("x", 6000) + "\n")
	hash := sha256.Sum256(data)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(external, "sibling"), data, 0600); err != nil {
		t.Fatal(err)
	}
	r, err := New(Policy{Version: 1, Root: root, OriginalHome: t.TempDir(), ProtectedRoots: []string{}, Rules: []Rule{}}, []Grant{{path, hex.EncodeToString(hash[:]), int64(len(data))}})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, err = r.Read(context.Background(), Request{Path: path}); err != nil {
		t.Fatal(err)
	}
	if _, err = r.Read(context.Background(), Request{Path: filepath.Join(external, "sibling")}); err == nil {
		t.Fatal("exact grant widened to sibling")
	}
	if err = os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = r.Read(context.Background(), Request{Path: path}); err == nil {
		t.Fatal("replacement with equal bytes accepted")
	}
}

func TestOriginalFileBoundaryRefusals(t *testing.T) {
	for _, kind := range []string{"file-replace", "root-replace", "symlink", "parent-symlink", "mutation", "cancel"} {
		t.Run(kind, func(t *testing.T) {
			r, path := fixture(t, "original\n")
			ctx := context.Background()
			switch kind {
			case "file-replace":
				r.afterOpen = func(*os.File) { os.Rename(path, path+".old"); os.WriteFile(path, []byte("original\n"), 0600) }
			case "root-replace":
				r.afterOpen = func(*os.File) { os.Rename(r.policy.Root, r.policy.Root+"-old"); os.Mkdir(r.policy.Root, 0700) }
				t.Cleanup(func() { os.RemoveAll(r.policy.Root + "-old") })
			case "symlink":
				os.Remove(path)
				os.Symlink("missing", path)
			case "parent-symlink":
				nested := filepath.Join(r.policy.Root, "alias")
				os.Symlink(t.TempDir(), nested)
				path = filepath.Join(nested, "unknown")
			case "mutation":
				r.afterOpen = func(*os.File) { os.WriteFile(path, []byte("changed!\n"), 0600) }
			case "cancel":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			if _, err := r.Read(ctx, Request{Path: path}); err == nil {
				t.Fatal("invalid source exposed")
			}
		})
	}
}

func TestEmptyBOMCRLFAndInvalidText(t *testing.T) {
	for _, text := range []string{"", "\ufeff", "a\r\nb", "a\n", "\n"} {
		r, path := fixture(t, text)
		page, err := r.Read(context.Background(), Request{Path: path})
		if err != nil {
			t.Fatalf("%q: %v", text, err)
		}
		if page.Metadata.Source.Bytes != int64(len(text)) {
			t.Fatal("original byte identity lost")
		}
	}
	for _, text := range []string{"a\x00b", string([]byte{0xff})} {
		r, path := fixture(t, text)
		if _, err := r.Read(context.Background(), Request{Path: path}); err == nil {
			t.Fatal("nontext source accepted")
		}
	}
}

func TestPolicyRestrictionsAndNativeWildcards(t *testing.T) {
	for _, v := range []struct {
		pattern, value string
		want           bool
	}{{"a[1]", "a1", false}, {"a[1]", "a[1]", true}, {"?", "😀", false}, {"??", "😀", true}, {"x/*", "x/a/b", true}, {"read *", "read", true}} {
		if got := wildcard(v.pattern, v.value); got != v.want {
			t.Fatalf("wildcard %q %q=%v", v.pattern, v.value, got)
		}
	}
	for _, rule := range []Rule{{"read", "source.txt", "deny"}, {"tool.use", "read:*source.txt", "deny"}, {"tool.use", "repo_read", "deny"}, {"*", "*", "ask"}} {
		r, path := fixture(t, "content")
		r.policy.Rules = []Rule{rule}
		if _, err := r.Read(context.Background(), Request{Path: path}); err == nil {
			t.Fatalf("restriction ignored: %+v", rule)
		}
	}
	r, path := fixture(t, "content")
	r.policy.ProtectedRoots = []string{filepath.Dir(path)}
	if _, err := r.Read(context.Background(), Request{Path: path}); err == nil {
		t.Fatal("protected root read")
	}
}
