package contracts

import (
	"reflect"
	"testing"
)

func TestTagScoreWeightsRequestTags(t *testing.T) {
	comp := []string{TagAPHeavy, TagFast8, TagFrontlineWeak}

	cases := []struct {
		name string
		req  []string
		want int
	}{
		{"no request tags", nil, 0},
		{"ap surplus favours ap comp", []string{TagAPSurplus}, 2},
		{"ad surplus penalises ap comp", []string{TagADSurplus}, -2},
		{"need frontline penalises weak frontline", []string{TagNeedFrontline}, -2},
		{"win streak favours fast8", []string{TagWinStreak}, 2},
		{"direct comp tag", []string{TagFast8}, 2},
	}
	for _, tc := range cases {
		if got := TagScore(comp, tc.req); got != tc.want {
			t.Errorf("%s: TagScore = %d, want %d", tc.name, got, tc.want)
		}
	}
	if got := TagScore(nil, []string{TagWinStreak}); got != 0 {
		t.Errorf("comp without tags should score 0, got %d", got)
	}
}

func TestNormalizeTags(t *testing.T) {
	got := NormalizeTags([]string{" AP_HEAVY ", "ap_heavy", "", "unknown_tag", "Win_Streak"})
	if !reflect.DeepEqual(got, []string{"ap_heavy", "win_streak"}) {
		t.Errorf("NormalizeTags = %v", got)
	}
	if NormalizeTags(nil) != nil || NormalizeTags([]string{"x"}) != nil {
		t.Error("empty result should be nil")
	}
}
