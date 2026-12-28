package common

import "github.com/bytedance/sonic"

// SortedRequestJSON keeps request bodies and embedded tool JSON that hold Go
// maps, such as tool schemas and tool arguments, stable across identical
// requests, while retaining Sonic's default encoding behavior apart from map
// key order.
var SortedRequestJSON = sonic.Config{SortMapKeys: true}.Froze()
