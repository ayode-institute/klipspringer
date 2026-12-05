// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package envpolicy

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

// strictDecoder refuses unknown fields and trailing content, so a declaration
// cannot smuggle a field this package does not understand (in particular a value:
// an unknown-field refusal is what makes a committed secret impossible to express).
type strictDecoder struct{ decoder *json.Decoder }

func newStrictDecoder(data []byte) strictDecoder {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	return strictDecoder{decoder: decoder}
}

func (d strictDecoder) decode(out any) error {
	if err := d.decoder.Decode(out); err != nil {
		return err
	}
	if err := d.decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return errors.New("trailing content after the declaration")
	}
	return nil
}
