package totp

import (
	"testing"
	"time"
)

// Примеры из RFC 6238 (последние 6 цифр); ключ — «12345678901234567890».
func TestCode(t *testing.T) {
	const key = "gezd gnbv-gy3t qojq GEZD GNBV GY3T QOJQ"
	for at, want := range map[int64]string{59: "287082", 1111111109: "081804", 1111111111: "050471", 1234567890: "005924", 2000000000: "279037", 20000000000: "353130"} {
		if got, _, err := Code(key, time.Unix(at, 0)); got != want || err != nil {
			t.Errorf("%d: %s, нужно %s (%v)", at, got, want, err)
		}
	}
	if _, left, _ := Code(key, time.Unix(59, 0)); left != time.Second {
		t.Error("осталось", left)
	}
}

func TestKey(t *testing.T) {
	if k, err := Key(" jbsw y3dp ehpk 3pxp "); k != "JBSWY3DPEHPK3PXP" || err != nil {
		t.Error(k, err)
	}
	for _, bad := range []string{"", "123456", "JBSWY3DP", "пароль", "otpauth://totp/x?secret=JBSWY3DPEHPK3PXP", "JBSWY3DPEHPK3PX1"} {
		if k, err := Key(bad); err == nil {
			t.Errorf("%q — ключ %q", bad, k)
		}
	}
}
