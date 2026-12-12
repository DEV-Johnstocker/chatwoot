package profile

import "testing"

func TestSpeaksAsWomanReadsTheToneParticles(t *testing.T) {
	cases := []struct {
		name string
		tone string
		want bool
	}{
		{"asks for ค่ะ and forbids ครับ", `สุภาพ เป็นกันเอง ใช้ "ค่ะ" และ "คะ" เสมอ ห้ามใช้ "ครับ" ตอบสั้น`, true},
		{"ends with ครับ", `ภาษาไทย เป็นกันเอง ลงท้าย "ครับ" สะกดถูก ไม่ใช้อีโมจิ`, false},
		{"English tone naming ค่ะ/นะคะ", "Friendly and short. Reply in the customer's language; in Thai use ค่ะ/นะคะ.", true},
		{"asks for ครับ and forbids ค่ะ and คะ", `ลงท้าย "ครับ" ห้ามใช้ "ค่ะ" ไม่ใช้ "คะ"`, false},
		{"English never before the particle", "Use ครับ. Never write ค่ะ or คะ.", false},
		{"คะ inside a word does not count", "ตอบสั้น ไม่พูดถึงคะแนนรีวิว ลงท้ายครับ", false},
		{"no particle at all", "Friendly and short.", false},
		{"empty", "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Arrange
			p := Profile{AccountID: 1, Tone: c.tone}

			// Act
			got := p.SpeaksAsWoman()

			// Assert
			if got != c.want {
				t.Fatalf("SpeaksAsWoman(%q) = %v, want %v", c.tone, got, c.want)
			}
		})
	}
}
