package server

import (
	"strconv"
	"strings"

	"github.com/Autumn-27/artex/internal/envcompat"
)

// deliveryReportV2Enabled controls the ARTEX-Pro B1 developer delivery-report
// layer. Approved default: on; GHOUL_DELIVERY_REPORT_V2=off (or legacy
// ARTEX_DELIVERY_REPORT_V2=off) returns the exact pre-B1 behavior.
func deliveryReportV2Enabled() bool {
	v := strings.TrimSpace(envcompat.Get("GHOUL_DELIVERY_REPORT_V2", "ARTEX_DELIVERY_REPORT_V2"))
	if v == "" {
		return true
	}
	if b, err := strconv.ParseBool(v); err == nil {
		return b
	}
	switch strings.ToLower(v) {
	case "on", "yes":
		return true
	case "off", "no":
		return false
	}
	return true
}
