package stockradar

import (
	"bytes"

	"marketwatch/internal/stockdirectory"
)

const (
	maxSymbols      = stockdirectory.MaxSymbols
	maxCatalogBytes = stockdirectory.MaxBytes
)

var errInvalidCatalog = stockdirectory.ErrInvalid

type listing = stockdirectory.Listing

func parseCatalog(raw []byte) ([]listing, error) {
	if len(raw) > maxCatalogBytes {
		return nil, errInvalidCatalog
	}
	return stockdirectory.Parse(bytes.NewReader(raw))
}
