package git

import (
	"fmt"
	"path/filepath"
	"strings"
)

// CollectAll собирает свежие патчи всех репозиториев по порядку.
//
// При ошибке в любом репозитории сбор останавливается, ошибка называет
// этот репозиторий. Частичный результат не возвращается, поэтому
// буфер обмена не будет заменён неполным патчем.
func CollectAll(roots []string) ([]RepoDiff, error) {
	diffs := make([]RepoDiff, 0, len(roots))
	for _, root := range roots {
		diff, err := Collect(root)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Base(root), err)
		}
		diffs = append(diffs, diff)
	}
	return diffs, nil
}

// IncludeCount возвращает число репозиториев, чьи патчи реально вошли
// в объединённый вывод. Репозитории без изменений не учитываются.
func IncludeCount(diffs []RepoDiff) int {
	count := 0
	for _, d := range diffs {
		if d.Patch != "" {
			count++
		}
	}
	return count
}

// Combine объединяет патчи репозиториев в один текстовый результат.
//
// Каждый репозиторий с изменениями предваряется заголовком с именем,
// веткой и HEAD, за которым следует его полный немодифицированный патч.
// Репозитории без изменений пропускаются, порядок сохраняется.
// Результат пуст, если изменений нет.
func Combine(diffs []RepoDiff) string {
	var b strings.Builder
	for _, d := range diffs {
		if d.Patch == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "# Repository: %s\n", d.Name)
		fmt.Fprintf(&b, "# Branch: %s\n", d.Branch)
		fmt.Fprintf(&b, "# HEAD: %s\n\n", d.Head)
		b.WriteString(strings.TrimSuffix(d.Patch, "\n"))
		b.WriteString("\n")
	}
	return b.String()
}
