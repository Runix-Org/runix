package localeformat

/*
#cgo pkg-config: Qt6Core
#cgo CXXFLAGS: -std=c++17
#cgo LDFLAGS: -lstdc++
#include "catalog.h"
*/
import "C"

import (
	"encoding/json"
	"fmt"
	"unsafe"

	"golang.org/x/text/language"
	"runix/internal/formattinglocale"
)

// Catalog builds canonical supported regional choices from Qt's own locale data.
func Catalog() *formattinglocale.Catalog {
	var size C.size_t
	data := C.runix_locale_catalog(&size)
	if data == nil {
		panic("could not allocate Qt locale catalog")
	}
	defer C.free(unsafe.Pointer(data))
	var choices []formattinglocale.Choice
	if err := json.Unmarshal(unsafe.Slice((*byte)(unsafe.Pointer(data)), int(size)), &choices); err != nil {
		panic(fmt.Errorf("invalid Qt locale catalog: %w", err))
	}
	canonical := choices[:0]
	for _, choice := range choices {
		tag, err := language.Parse(choice.Code)
		if err != nil {
			continue
		}
		choice.Code = tag.String()
		canonical = append(canonical, choice)
	}
	return formattinglocale.NewCatalog(canonical)
}
