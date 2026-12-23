package admin

// Thai lines for why somebody cannot act in the Inbox (identity.Reason; see
// i18n_th.go). Issue: DEV-Johnstocker/chatwoot#1
func init() {
	addThai(map[string]string{
		"You cannot answer chats of this business.":                             "คุณไม่มีสิทธิ์ตอบแชตของธุรกิจนี้",
		"This business is not connected to the Inbox yet. Ask the Pronto team.": "ธุรกิจนี้ยังไม่ได้เชื่อมต่อกับกล่องข้อความ กรุณาติดต่อทีม Pronto",
		"Your chat access could not be set up. Ask the Pronto team.":            "ตั้งค่าสิทธิ์ตอบแชตของคุณไม่สำเร็จ กรุณาติดต่อทีม Pronto",
		"The chats cannot be reached right now. Try again in a moment.":         "ตอนนี้ยังเข้าถึงแชตไม่ได้ กรุณาลองใหม่อีกครั้งในอีกสักครู่",
	})
}
