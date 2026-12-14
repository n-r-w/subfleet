// Package jsonopts provides JSON options for preserving recorded values.
package jsonopts

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
)

// PreserveNumbers keeps numbers decoded into any as JSON values instead of rounding them to float64.
func PreserveNumbers() json.Options {
	return json.WithUnmarshalers(json.UnmarshalFromFunc(func(dec *jsontext.Decoder, dst *any) error {
		if dec.PeekKind() != jsontext.KindNumber {
			return errors.ErrUnsupported
		}
		value, err := dec.ReadValue()
		if err != nil {
			return err
		}
		*dst = value.Clone()
		return nil
	}))
}
