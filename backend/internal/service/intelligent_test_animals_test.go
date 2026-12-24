package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestIntelligentTestAnimalsAreUniqueAndNumerous(t *testing.T) {
	t.Parallel()
	require.GreaterOrEqual(t, len(intelligentTestAnimals), 100)
	seen := map[string]bool{}
	for _, animal := range intelligentTestAnimals {
		require.NotEmpty(t, animal)
		require.False(t, seen[animal], "duplicate animal %q", animal)
		seen[animal] = true
	}
}

func TestPickIntelligentTestAnimalAvoidsLastChoice(t *testing.T) {
	t.Parallel()
	for _, excluded := range []string{"企鹅", "帝企鹅", "熊猫", "小熊猫"} {
		require.NotContains(t, intelligentRidingAnimals, excluded)
	}
	first := pickIntelligentTestAnimal("")
	for i := 0; i < 256; i++ {
		next := pickIntelligentTestAnimal(first)
		require.NotEqual(t, first, next)
		if next != "鹈鹕" {
			require.Contains(t, intelligentRidingAnimals, next)
		}
		require.NotContains(t, intelligentAnimeCharacters, next)
		require.Equal(t, next, intelligentJudgeAnimal(intelligentAnimalHTMLPrompt(next)))
		for _, excluded := range []string{"抹香鲸", "海豚", "海马", "金鱼", "眼镜蛇", "蚓螈", "水母", "海星", "蜗牛", "蚯蚓", "佛法僧"} {
			require.NotEqual(t, excluded, next)
		}
		first = next
	}
}

func TestIntelligentAnimalHTMLPromptInsertsName(t *testing.T) {
	t.Parallel()
	prompt := intelligentAnimalHTMLPrompt("火烈鸟")
	require.Contains(t, prompt, "绘制一个火烈鸟骑自行车")
	require.Contains(t, prompt, "不要依赖我本地的AGENTS.md")
}

func TestPelicanCustomAnimalSettingsAndRescore(t *testing.T) {
	svc := &IntelligentTestService{}
	cfg := IntelligentTestConfig{Evaluator: "svg_structure", Prompt: "draw", TimeoutSeconds: 600,
		AccountScope: "apikey", Animals: " 鹈鹕，长尾山雀,鹈鹕、雪山灰狼 "}
	require.NoError(t, validateIntelligentTestConfig(&cfg, DefaultIntelligentTestEvaluators(), true))
	require.Equal(t, "鹈鹕、长尾山雀、雪山灰狼", cfg.Animals)
	for _, name := range []string{"鹈鹕", "长尾山雀", "雪山灰狼", "鹈鹕"} {
		prompt := svc.pelicanPromptFor("pelican", name)
		require.Equal(t, name, intelligentJudgeAnimal(prompt))
	}
	for i := 0; i < 12; i++ {
		previous := svc.lastAnimal
		selected := intelligentJudgeAnimal(svc.pelicanPromptFor("pelican", cfg.Animals))
		require.Contains(t, []string{"鹈鹕", "长尾山雀", "雪山灰狼"}, selected)
		require.NotEqual(t, previous, selected)
	}
	cfg.Animals = "鹈鹕<script>"
	require.Error(t, validateIntelligentTestConfig(&cfg, DefaultIntelligentTestEvaluators(), true))
	cfg.Animals, cfg.AccountScope = "", "unknown"
	require.Error(t, validateIntelligentTestConfig(&cfg, DefaultIntelligentTestEvaluators(), true))
}

func TestAdminPelicanRunPicksRandomAnimal(t *testing.T) {
	t.Parallel()
	svc := &IntelligentTestService{}
	req := svc.withAdminPelicanAnimal(IntelligentTestEnqueue{TestTypes: []string{"pelican", "candy"}})
	require.Empty(t, req.Prompts)
	require.NotNil(t, req.PromptFor)
	prompt := req.PromptFor("pelican", "")
	require.Contains(t, prompt, "骑自行车的2D动画")
	require.Contains(t, prompt, `width="1200" height="800" viewBox="0 0 1200 800"`)
	require.NotEmpty(t, intelligentJudgeAnimal(prompt), "prompt %q should name a known subject", prompt)
	require.Empty(t, req.PromptFor("candy", ""))
	kept := svc.withAdminPelicanAnimal(IntelligentTestEnqueue{TestTypes: []string{"pelican"}, Prompts: map[string]string{"pelican": "keep"}})
	require.Equal(t, "keep", kept.Prompts["pelican"])
	require.Nil(t, kept.PromptFor)
	scheduled := svc.withAdminPelicanAnimal(IntelligentTestEnqueue{TestTypes: []string{"pelican"}, Source: IntelligentTestSourcePelicanSchedule})
	require.Empty(t, scheduled.Prompts)
	require.Nil(t, scheduled.PromptFor)
}

func TestAdminPelicanBatchPicksDifferentAnimals(t *testing.T) {
	t.Parallel()
	svc := &IntelligentTestService{}
	req := svc.withAdminPelicanAnimal(IntelligentTestEnqueue{TestTypes: []string{"pelican"}})
	first := IntelligentTestPromptOverride(req, "pelican", "")
	second := IntelligentTestPromptOverride(req, "pelican", "")
	require.NotEqual(t, first, second)
	require.Equal(t, "keep-all", IntelligentTestPromptOverride(IntelligentTestEnqueue{
		Prompts:   map[string]string{"pelican": "keep-all"},
		PromptFor: req.PromptFor,
	}, "pelican", "鹈鹕"))
}

func TestPelicanSlotKeyTruncatesToThirtyMinutes(t *testing.T) {
	t.Parallel()
	now, err := time.Parse(time.RFC3339, "2026-09-20T03:37:44Z")
	require.NoError(t, err)
	require.Equal(t, "pelican-slot-202609200330", pelicanSlotKey(now))
	same, err := time.Parse(time.RFC3339, "2026-09-20T03:39:59Z")
	require.NoError(t, err)
	require.Equal(t, "pelican-slot-202609200330", pelicanSlotKey(same))
	next, err := time.Parse(time.RFC3339, "2026-09-20T04:00:00Z")
	require.NoError(t, err)
	require.Equal(t, "pelican-slot-202609200400", pelicanSlotKey(next))
}

func TestPelicanInBeijingWindowIsEightToMidnight(t *testing.T) {
	t.Parallel()
	parse := func(s string) time.Time {
		t.Helper()
		ts, err := time.Parse(time.RFC3339, s)
		require.NoError(t, err)
		return ts
	}
	require.True(t, pelicanInBeijingWindow(parse("2026-09-20T00:00:00Z")))     // 08:00
	require.True(t, pelicanInBeijingWindow(parse("2026-09-20T15:59:59Z")))     // 23:59
	require.True(t, pelicanInBeijingWindow(parse("2026-09-20T16:00:00Z")))     // 24:00 final slot
	require.True(t, pelicanInBeijingWindow(parse("2026-09-20T16:00:00.001Z"))) // timer wakeup
	require.True(t, pelicanInBeijingWindow(parse("2026-09-20T16:03:00Z")))     // retry the same slot
	require.True(t, pelicanInBeijingWindow(parse("2026-09-20T16:29:59Z")))     // last slot's end
	require.False(t, pelicanInBeijingWindow(parse("2026-09-20T16:30:00Z")))    // no 00:30 slot
	require.False(t, pelicanInBeijingWindow(parse("2026-09-19T23:59:59Z")))    // 07:59
	start := parse("2026-09-20T00:00:00Z")
	runs := 0
	for at := start; at.Before(start.Add(24 * time.Hour)); at = at.Add(pelicanScheduleInterval) {
		if pelicanInBeijingWindow(at) {
			runs++
		}
	}
	require.Equal(t, 33, runs)
	require.Equal(t, runs, pelicanUserPageSize)
}

func TestPelicanNextBoundaryAlignsToThirtyMinutes(t *testing.T) {
	t.Parallel()
	now, err := time.Parse(time.RFC3339, "2026-09-19T23:50:00Z") // 07:50 Beijing
	require.NoError(t, err)
	next := pelicanNextBoundary(now)
	require.Equal(t, "2026-09-20T08:00:00+08:00", next.Format(time.RFC3339))
	require.True(t, pelicanInBeijingWindow(next))
	inside, err := time.Parse(time.RFC3339, "2026-09-20T00:07:00Z") // 08:07 Beijing
	require.NoError(t, err)
	require.Equal(t, "2026-09-20T08:30:00+08:00", pelicanNextBoundary(inside).Format(time.RFC3339))
	lastEvening := time.Date(2026, 9, 20, 23, 59, 59, 0, pelicanBeijingLocation())
	midnight := pelicanNextBoundary(lastEvening)
	require.Equal(t, "2026-09-21T00:00:00+08:00", midnight.Format(time.RFC3339))
	require.True(t, pelicanInBeijingWindow(midnight))
	require.False(t, pelicanInBeijingWindow(pelicanNextBoundary(midnight)))
}

func TestVisualJudgeUsesRequestedAnimal(t *testing.T) {
	for _, animal := range []string{"豆娘", "海豚", "鹈鹕", "大王酸浆鱿", "企鹅", "帝企鹅", "熊猫", "小熊猫", "哆啦A梦", "江户川柯南", "路飞"} {
		prompt := intelligentAnimalHTMLPrompt(animal)
		require.Contains(t, prompt, "创建一个HTML，内容是SVG绘制一个"+animal+"骑自行车")
		require.Contains(t, prompt, "不使用 JavaScript")
		require.NotContains(t, prompt, "带脚")
		require.NotContains(t, prompt, "脚踩")
		require.Equal(t, animal, intelligentJudgeAnimal(prompt))
	}
	require.Equal(t, "鹈鹕", intelligentJudgeAnimal("Generate a pelican riding a bicycle."))
	require.Empty(t, intelligentJudgeAnimal("unrelated custom task"))
}
