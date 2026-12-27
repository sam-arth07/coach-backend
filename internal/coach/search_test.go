package coach

import (
	"slices"
	"testing"
)

func TestSearch(t *testing.T) {
	coach := func(name, subject, category, bio, mode string) Coach {
		return Coach{
			Name: name, Subcategory: &subject, CategoryIDs: []string{category}, Bio: bio, DeliveryMode: mode,
			Location: "Koregaon Park, Pune", AudienceTypes: []string{"KIDS"},
		}
	}
	coaches := []Coach{
		coach("Meera", "Dance", "dance", "I also use yoga to warm up.", "IN_PERSON"),
		coach("Asha", "Hatha yoga", "fitness", "For beginners.", "REMOTE"),
		coach("Priya Rao", "Yoga", "fitness", "I help people with back pain.", "BOTH"),
		coach("Ravi Kumar", "Swimming", "fitness", "Start in the shallow end.", "IN_PERSON"),
		coach("Martha", "C++", "coding", "", "REMOTE"),
	}
	coaches[1].Location = "Indiranagar, Bengaluru"
	coaches[4].Location, coaches[4].AudienceTypes = "", nil
	names := map[string]string{"fitness": "Fitness", "dance": "Dance", "coding": "Coding"}

	for query, want := range map[string][]string{
		"yoga":               {"Asha", "Priya Rao", "Meera"},
		"Yoga teacher":       {"Asha", "Priya Rao", "Meera"},
		"yoga for back pain": {"Priya Rao"},
		"yoga for knee pain": {"Priya Rao"},
		"yoga astronomy":     {"Asha", "Priya Rao", "Meera"},
		"online yoga":        {"Asha", "Priya Rao"},
		"swim":               {"Ravi Kumar"},
		"swimmer":            {"Ravi Kumar"},
		"swi":                {"Ravi Kumar"},
		"swmming lessons":    {"Ravi Kumar"},
		"swmming for kids":   {"Ravi Kumar"},
		"paint online":       {"Asha", "Priya Rao", "Martha"},
		"yoga koregoan":      {"Priya Rao", "Meera"},
		"onlien yoga":        {"Asha", "Priya Rao"},
		"men's grooming":     {},
		"kid's dance":        {"Meera"},
		"dancing":            {"Meera"},
		"ravi kumar":         {"Ravi Kumar"},
		"art":                {},
		"c++":                {"Martha"},
		"dance in pune":      {"Meera"},
		"coding for kids":    {"Meera", "Asha", "Priya Rao", "Ravi Kumar", "Martha"},
		"yoag":               {},
		"hahta":              {"Asha"},
		"astronomy":          {},
		"%":                  {"Meera", "Asha", "Priya Rao", "Ravi Kumar", "Martha"},
		"teacher":            {"Meera", "Asha", "Priya Rao", "Ravi Kumar", "Martha"},
	} {
		got := []string{}
		for _, c := range search(coaches, names, query) {
			got = append(got, c.Name)
		}
		slices.Sort(got)
		sorted := slices.Sorted(slices.Values(want))
		if !slices.Equal(got, sorted) {
			t.Errorf("search %q = %v, want %v", query, got, want)
		}
	}

	if got := search(coaches, names, "yoga"); got[2].Name != "Meera" {
		t.Errorf("who only mentions yoga comes last, got %s", got[2].Name)
	}
	if got := search(coaches, names, "coding for kids"); got[0].Name != "Martha" {
		t.Errorf("who teaches it comes first, got %s", got[0].Name)
	}
}
