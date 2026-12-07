package common_test

import (
	"testing"

	"github.com/labring/aiproxy/core/common"
	"github.com/smartystreets/goconvey/convey"
	"github.com/stretchr/testify/require"
)

func TestShortUUID(t *testing.T) {
	convey.Convey("ShortUUID", t, func() {
		convey.Convey("should return a 32-character hex string", func() {
			uid := common.ShortUUID()
			convey.So(len(uid), convey.ShouldEqual, 32)
		})

		convey.Convey("should be unique", func() {
			uid1 := common.ShortUUID()
			uid2 := common.ShortUUID()
			convey.So(uid1, convey.ShouldNotEqual, uid2)
		})
	})
}

func TestNonNil(t *testing.T) {
	t.Parallel()

	one, two := 1, 2

	// A slice without a nil element is returned as is.
	items := []*int{&one, &two}
	require.Same(t, &items[0], &common.NonNil(items)[0])

	// A slice with nil elements is copied without them, the input is left as is.
	items = []*int{&one, nil, &two, nil}
	kept := common.NonNil(items)

	require.Equal(t, []*int{&one, &two}, kept)
	require.Len(t, items, 4)
	require.Nil(t, items[1])

	require.Empty(t, common.NonNil[int](nil))
}
