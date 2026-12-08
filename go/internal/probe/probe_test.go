package probe

import "testing"

func TestScoreBreakdown(t *testing.T) {
	sc, items := ScoreBreakdown(
		map[string]any{"hosting": true, "proxy": false},
		map[string]any{"tzMismatch": true, "relayMs": 150},
		map[string]any{"proxy": true, "type": "VPN", "risk": 75},
	)
	// 100 - 60(hosting) - 30(rep proxy) - 20(risk>66) - 10(tz) - 10(relay) = -30 -> floor 10
	if sc != 10 {
		t.Fatalf("expected floor score 10, got %d (items=%#v)", sc, items)
	}
	if len(items) < 5 {
		t.Fatalf("expected at least 5 breakdown items, got %d", len(items))
	}

	sc2, items2 := ScoreBreakdown(
		map[string]any{"hosting": false, "proxy": false},
		map[string]any{"tzMismatch": false, "relayMs": 45},
		map[string]any{"proxy": false, "risk": 5},
	)
	if sc2 != 100 {
		t.Fatalf("expected clean score 100, got %d (items=%#v)", sc2, items2)
	}
}
