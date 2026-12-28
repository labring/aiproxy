package utils

import "github.com/bytedance/sonic"

// SortedRequestJSON keeps converted request bodies and embedded tool JSON stable
// while retaining Sonic's default encoding behavior apart from map key order.
var SortedRequestJSON = sonic.Config{SortMapKeys: true}.Froze()
