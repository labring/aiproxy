package utils

import "github.com/labring/aiproxy/core/common"

// SortedRequestJSON keeps converted request bodies and embedded tool JSON stable
// while retaining Sonic's default encoding behavior apart from map key order.
var SortedRequestJSON = common.SortedRequestJSON
