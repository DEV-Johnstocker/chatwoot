// The two emails Pronto sends a person: plain text, Thai first and English
// below. They name no business and no inviter, so a mistyped address learns
// nothing.
// Issue: DEV-Johnstocker/chatwoot#1
package people

import "strings"

// inviteEmail is the email for a new person.
func inviteEmail(link string) (subject, body string) {
	return "คำเชิญเข้าใช้งาน Pronto / Your Pronto invitation", withLink(`คุณได้รับเชิญให้ใช้งาน Pronto
กดลิงก์นี้เพื่อตั้งรหัสผ่าน ลิงก์ใช้ได้ครั้งเดียว ภายใน 7 วัน

{link}

หากคุณไม่ได้คาดว่าจะได้รับอีเมลนี้ ไม่ต้องทำอะไร

----

You have been invited to use Pronto.
Open this link to set your password. It works once, for 7 days.

{link}

If you were not expecting this email, you can ignore it.
`, link)
}

// resetEmail is the email for a forgotten password.
func resetEmail(link string) (subject, body string) {
	return "ตั้งรหัสผ่าน Pronto ใหม่ / Reset your Pronto password", withLink(`มีการขอตั้งรหัสผ่านใหม่สำหรับบัญชี Pronto ของคุณ
กดลิงก์นี้เพื่อตั้งรหัสผ่านใหม่ ลิงก์ใช้ได้ครั้งเดียว ภายใน 1 ชั่วโมง

{link}

หากคุณไม่ได้เป็นผู้ขอ ไม่ต้องทำอะไร รหัสผ่านเดิมยังใช้ได้

----

Someone asked to reset the password of your Pronto account.
Open this link to choose a new password. It works once, for 1 hour.

{link}

If this was not you, ignore this email. Your password has not changed.
`, link)
}

func withLink(body, link string) string {
	return strings.ReplaceAll(body, "{link}", link)
}
