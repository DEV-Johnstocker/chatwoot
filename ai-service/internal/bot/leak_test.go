package bot

import (
	"context"
	"testing"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/memory"
)

// Issue: DEV-Johnstocker/chatwoot#1 — STAGING answer check "clips per day"
// (2026-11-23) sent the model's English planning note to a Thai customer.
func TestDropPlanningLeak(t *testing.T) {
	cases := []struct {
		name, reply, customer, want string
		dropped                     bool
	}{
		{
			name:     "draft, planning note, final answer keeps only the final answer",
			reply:    "ตอบว่า: จากที่ทีมลองใช้ Codex แพ็กเกจ Plus ตัดได้ราว 4–5 คลิปต่อวันครับ Let me reply in Thai only, customer wrote Thai. ตัดได้ราว 4–5 คลิปต่อวันครับ ขึ้นกับความยาวคลิปครับ",
			customer: "ตัดได้วันละกี่คลิป",
			want:     "ตัดได้ราว 4–5 คลิปต่อวันครับ ขึ้นกับความยาวคลิปครับ",
			dropped:  true,
		},
		{
			name:     "planning note at the end is removed",
			reply:    "ราคา 3,900 บาทครับ\nNote: the customer asked about the price, so I answered it.",
			customer: "ราคาเท่าไหร่",
			want:     "ราคา 3,900 บาทครับ",
			dropped:  true,
		},
		{
			name:     "planning note in the middle is removed, both answers stay",
			reply:    "ราคา 3,900 บาทครับ I should also mention the coupon here. ใส่คูปอง JOHN99 ลดเพิ่ม 99 บาทครับ",
			customer: "ราคาเท่าไหร่",
			want:     "ราคา 3,900 บาทครับ ใส่คูปอง JOHN99 ลดเพิ่ม 99 บาทครับ",
			dropped:  true,
		},
		{
			name:     "a draft label alone is removed",
			reply:    "ตอบว่า: ราคา 3,900 บาทครับ",
			customer: "ราคาเท่าไหร่",
			want:     "ราคา 3,900 บาทครับ",
			dropped:  true,
		},
		{
			name:     "english product names and links stay",
			reply:    "ใช้ John Auto Cut กับ Codex Plus ได้เลยครับ https://example.com/c/1",
			customer: "ใช้กับ Codex ได้ไหม",
			want:     "ใช้ John Auto Cut กับ Codex Plus ได้เลยครับ https://example.com/c/1",
		},
		{
			name:     "a long english course name without planning words stays",
			reply:    "คอร์ส AI Video Editing Masterclass for Beginners ราคา 3,900 บาทครับ",
			customer: "คอร์สชื่ออะไร",
			want:     "คอร์ส AI Video Editing Masterclass for Beginners ราคา 3,900 บาทครับ",
		},
		{
			name:     "an english reply to an english customer is untouched",
			reply:    "It costs 3,900 baht. Let me know if you want the link.",
			customer: "How much is it?",
			want:     "It costs 3,900 baht. Let me know if you want the link.",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Act
			got, dropped := dropPlanningLeak(tc.reply, tc.customer)

			// Assert
			if got != tc.want {
				t.Errorf("dropPlanningLeak() = %q, want %q", got, tc.want)
			}
			if dropped != tc.dropped {
				t.Errorf("dropped = %v, want %v", dropped, tc.dropped)
			}
		})
	}
}

// The answer check and live replies share Answer, so the guard runs there.
func TestAnswer_DropsPlanningNoteBeforeTheCustomerSeesIt(t *testing.T) {
	// Arrange
	l := &fakeLLM{reply: "ตอบว่า: ตัดได้ราว 4–5 คลิปครับ Let me reply in Thai only, customer wrote Thai. ตัดได้ราว 4–5 คลิปต่อวันครับ"}
	b := answerBot(l, &recordingRetriever{}, nil)

	// Act
	res, _, err := b.Answer(context.Background(), 1, 0, []memory.Turn{{Role: "user", Content: "ตัดได้วันละกี่คลิป"}})

	// Assert
	if err != nil || res.Content != "ตัดได้ราว 4–5 คลิปต่อวันครับ" {
		t.Fatalf("reply = %q, err = %v; want only the final Thai answer", res.Content, err)
	}
}
