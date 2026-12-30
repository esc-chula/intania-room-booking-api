package shared

import "strings"

var legacyRoomAliases = map[string]string{
	"eng 100/large meeting room": "eng 100/large meeting",
	"eng 100/โถงชั้น12":          "eng 100/โถงชั้น 12",
	"eng 100/โถงชั้น 1":          "ลานกิจกรรม/โถงตึก 100 ชั้น 1",
	"eng 4/โถงตึก 4 ชั้น 1":      "ลานกิจกรรม/โถงตึก 4 ชั้น 1",
	"eng 3/wellness":             "eng 3/ห้อง wellness",
}

// RoomCatalogKey normalizes a room catalog label for lookup.
func RoomCatalogKey(label string) string {
	return strings.ToLower(strings.TrimSpace(label))
}

// LegacyRoomAlias returns the catalog key for a known Sheet alias, or an empty string.
func LegacyRoomAlias(label string) string {
	return legacyRoomAliases[RoomCatalogKey(label)]
}
