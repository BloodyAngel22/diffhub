// Package git выполняет команды Git через os/exec и собирает изменения
// рабочих копий без изменения реального индекса репозитория.
package git

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// Stats содержит статистику изменений рабочей копии.
type Stats struct {
	ChangedFiles int
	Additions    int
	Deletions    int
}

// RepoInfo — метаданные репозитория и статистика изменений без самого патча.
type RepoInfo struct {
	Root     string
	Name     string
	Branch   string
	Detached bool
	Head     string
	Stats    Stats
}

// RepoDiff — полный патч рабочей копии и метаданные репозитория.
type RepoDiff struct {
	RepoInfo
	Patch        string
	ChangedPaths []string
}

// gitEnvOverrides — переменные окружения Git, способные перенаправить
// команды в другой репозиторий. Наследовать их нельзя: DiffHub должен
// всегда работать с каталогом, указанным пользователем.
var gitEnvOverrides = []string{
	"GIT_DIR",
	"GIT_WORK_TREE",
	"GIT_INDEX_FILE",
	"GIT_OBJECT_DIRECTORY",
	"GIT_ALTERNATE_OBJECT_DIRECTORIES",
	"GIT_COMMON_DIR",
	"GIT_QUARANTINE_PATH",
	"GIT_NAMESPACE",
	"GIT_CEILING_DIRECTORIES",
	"GIT_CONFIG",
	"GIT_CONFIG_GLOBAL",
	"GIT_CONFIG_SYSTEM",
}

// diffFlags отключают цвет и внешние помощники diff, чтобы получить
// предсказуемый текстовый патч. Фильтры clean/textconv не отключаем
// намеренно: это изменило бы патч относительно ожиданий пользователя.
var diffFlags = []string{"--no-color", "--no-ext-diff", "--no-textconv"}

// runGitEnv выполняет команду Git в каталоге dir с изолированным
// окружением: перенаправляющие GIT_* переменные удаляются, extra
// добавляется последним. Все вызовы Git идут только через эту функцию.
// stdout и stderr захватываются раздельно: при успехе возвращается
// только stdout, чтобы предупреждения (например, от clean-фильтров
// репозитория) не попадали в патчи и машинный вывод Git; stderr
// используется только для диагностики ошибок.
func runGitEnv(extra []string, dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = sanitizedEnv(extra...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("git %s: %s", strings.Join(args, " "), msg)
	}
	return stdout.String(), nil
}

// runGit выполняет команду Git с изолированным окружением без дополнений.
func runGit(dir string, args ...string) (string, error) {
	return runGitEnv(nil, dir, args...)
}

// runIndexGit выполняет команду Git с временным индексом. Отключение
// core.splitIndex обязательно: иначе запись в копию link-файла создала бы
// новый sharedindex внутри реального .git каталога.
func runIndexGit(tempIndex, root string, args ...string) (string, error) {
	full := append([]string{"-c", "core.splitIndex=false"}, args...)
	return runGitEnv([]string{"GIT_INDEX_FILE=" + tempIndex}, root, full...)
}

// sanitizedEnv строит окружение без перенаправляющих GIT_* переменных.
// Переменные с префиксом GIT_CONFIG_ (config includes) также удаляются.
func sanitizedEnv(extra ...string) []string {
	var env []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if envOverrides[name] || strings.HasPrefix(name, "GIT_CONFIG_") {
			continue
		}
		env = append(env, kv)
	}
	return append(env, extra...)
}

var envOverrides = func() map[string]bool {
	m := make(map[string]bool, len(gitEnvOverrides))
	for _, name := range gitEnvOverrides {
		m[name] = true
	}
	return m
}()

// ExpandHome заменяет ведущую ~ на домашний каталог пользователя.
func ExpandHome(path string) string {
	if path == "~" || strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err == nil {
			if path == "~" {
				return home
			}
			return filepath.Join(home, path[2:])
		}
	}
	return path
}

// unquote удаляет одну согласованную пару окружающих кавычек, если она
// есть. Кавычки внутри пути не трогаются.
func unquote(s string) string {
	if len(s) >= 2 {
		first, last := s[0], s[len(s)-1]
		if (first == '"' || first == '\'') && first == last {
			return s[1 : len(s)-1]
		}
	}
	return s
}

// Validate проверяет, что путь является рабочей копией Git, и возвращает
// нормализованный корень репозитория. Поддерживаются связанные worktree.
func Validate(raw string) (string, error) {
	path := ExpandHome(unquote(strings.TrimSpace(raw)))
	if _, err := os.Stat(path); err != nil {
		return "", fmt.Errorf("cannot access %s: %v", path, err)
	}
	out, err := runGit(path, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", fmt.Errorf("%s is not a Git repository", path)
	}
	root := filepath.Clean(strings.TrimSpace(out))
	if _, err := os.Stat(root); err != nil {
		return "", fmt.Errorf("cannot access repository root %s: %v", root, err)
	}
	return root, nil
}

// loadMeta читает ветку, HEAD и проверяет пригодность репозитория.
// Возвращается полный хеш HEAD для согласованности патча и статистики.
func loadMeta(root string) (RepoInfo, string, error) {
	info := RepoInfo{Root: root, Name: filepath.Base(root)}

	// Зарегистрированный путь обязан по-прежнему быть корнем: worktree
	// мог переехать или ссылаться на другой репозиторий.
	out, err := runGit(root, "rev-parse", "--show-toplevel")
	if err != nil {
		return info, "", fmt.Errorf("%s is no longer a Git repository", root)
	}
	resolved := filepath.Clean(strings.TrimSpace(out))
	if resolved != filepath.Clean(root) {
		return info, "", fmt.Errorf("%s is no longer the repository root (Git resolves it to %s)", root, resolved)
	}

	headFull, err := runGit(root, "rev-parse", "HEAD")
	if err != nil {
		return info, "", fmt.Errorf("repository has no HEAD (empty repository); cannot collect a diff")
	}
	headFull = strings.TrimSpace(headFull)

	headShort, err := runGit(root, "rev-parse", "--short", headFull)
	if err != nil {
		return info, "", err
	}
	info.Head = strings.TrimSpace(headShort)

	// Неразрешённые конфликты дают неполный патч — отказываемся явно.
	unmerged, err := runGit(root, "ls-files", "-u")
	if err != nil {
		return info, "", err
	}
	if strings.TrimSpace(unmerged) != "" {
		return info, "", fmt.Errorf("repository has unresolved merge conflicts in the index")
	}

	branch, err := runGit(root, "branch", "--show-current")
	if err != nil {
		return info, "", err
	}
	branch = strings.TrimSpace(branch)
	if branch == "" {
		info.Detached = true
		info.Branch = "detached HEAD " + info.Head
	} else {
		info.Branch = branch
	}
	return info, headFull, nil
}

// prepareTempIndex создаёт копию реального индекса во временном каталоге.
// Копия, а не пустой индекс: в реальном индексе есть данные (частично
// индексированные файлы, intent-to-add, staged deletions), от которых
// зависит корректный итоговый патч. Возвращает путь к копии и функцию
// очистки, которую вызывающий обязан вызвать через defer.
func prepareTempIndex(root string) (string, func(), error) {
	gitDirOut, err := runGit(root, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return "", nil, err
	}
	gitDir := strings.TrimSpace(gitDirOut)

	tempDir, err := os.MkdirTemp("", "diffhub-index-*")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { os.RemoveAll(tempDir) }

	realIndex := filepath.Join(gitDir, "index")
	tempIndex := filepath.Join(tempDir, "index")
	// Индекса может не быть в свежем репозитории — это не ошибка.
	if err := copyFile(realIndex, tempIndex); err != nil && !os.IsNotExist(err) {
		cleanup()
		return "", nil, err
	}
	return tempIndex, cleanup, nil
}

// copyFile копирует файл по байтам, сохраняя права доступа.
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	info, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, info.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// stageUntracked отмечает новые файлы intent-to-add во временном
// индексе, чтобы git diff включил их в патч. Реальный индекс не меняется.
func stageUntracked(tempIndex, root string) error {
	_, err := runIndexGit(tempIndex, root, "add", "-N", ".")
	return err
}

// Info возвращает метаданные и статистику изменений без полного патча.
// Используется той же процедурой временного индекса, что и Collect,
// поэтому статистика совпадает с копируемым патчем, включая новые файлы.
func Info(root string) (RepoInfo, error) {
	info, head, err := loadMeta(root)
	if err != nil {
		return info, err
	}
	tempIndex, cleanup, err := prepareTempIndex(root)
	if err != nil {
		return info, err
	}
	defer cleanup()
	if err := stageUntracked(tempIndex, root); err != nil {
		return info, err
	}
	out, err := runIndexGit(tempIndex, root, append([]string{"diff", head, "--numstat"}, diffFlags...)...)
	if err != nil {
		return info, err
	}
	info.Stats = ParseNumstat(out)
	return info, nil
}

// Collect возвращает полный патч рабочей копии относительно HEAD.
// Патч, статистика и список изменённых файлов считаются по одному и
// тому же HEAD и одному и тому же временному индексу.
func Collect(root string) (RepoDiff, error) {
	diff := RepoDiff{}
	info, head, err := loadMeta(root)
	if err != nil {
		return diff, err
	}
	diff.RepoInfo = info

	tempIndex, cleanup, err := prepareTempIndex(root)
	if err != nil {
		return diff, err
	}
	defer cleanup()
	if err := stageUntracked(tempIndex, root); err != nil {
		return diff, err
	}

	flags := append([]string{"diff", head}, diffFlags...)

	patchOut, err := runIndexGit(tempIndex, root, append(append([]string{}, flags...), "--binary")...)
	if err != nil {
		return diff, err
	}
	diff.Patch = patchOut

	numstatOut, err := runIndexGit(tempIndex, root, append(append([]string{}, flags...), "--numstat")...)
	if err != nil {
		return diff, err
	}
	diff.Stats = ParseNumstat(numstatOut)

	// -z разделяет пути нулевым байтом, поэтому пути с пробелами
	// и кавычками не ломаются.
	namesOut, err := runIndexGit(tempIndex, root, append(append([]string{}, flags...), "--name-status", "-z")...)
	if err != nil {
		return diff, err
	}
	diff.ChangedPaths = parseNameStatus(namesOut)
	return diff, nil
}

// parseNameStatus разбирает вывод `git diff --name-status -z`.
// Для статусов R и C следуют два пути: старый и новый.
func parseNameStatus(out string) []string {
	parts := strings.Split(out, "\x00")
	var paths []string
	seen := make(map[string]bool)
	for i := 0; i < len(parts); i++ {
		token := parts[i]
		if token == "" {
			continue
		}
		status := strings.TrimSpace(token)
		if status == "" {
			continue
		}
		// Токен статуса может быть склеен с первым путём, если вывод
		// пришёл без завершающего нуля; статус всегда в начале токена.
		n := 1
		if strings.HasPrefix(status, "R") || strings.HasPrefix(status, "C") {
			n = 2
		}
		var batch []string
		if i+1+n <= len(parts) {
			batch = parts[i+1 : i+1+n]
			i += n
		}
		for _, p := range batch {
			if p == "" || seen[p] {
				continue
			}
			seen[p] = true
			paths = append(paths, p)
		}
	}
	return paths
}

// ParseNumstat суммирует вывод `git diff --numstat`. Строки бинарных
// изменений имеют вид "-\t-\tпуть": файл учитывается, строки — нет.
func ParseNumstat(out string) Stats {
	var stats Stats
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) < 3 {
			continue
		}
		stats.ChangedFiles++
		added, addErr := strconv.Atoi(fields[0])
		deleted, delErr := strconv.Atoi(fields[1])
		if addErr == nil && delErr == nil {
			stats.Additions += added
			stats.Deletions += deleted
		}
	}
	return stats
}

// SensitiveFiles возвращает пути с очевидно чувствительными именами,
// сохраняя порядок из патча. Проверка простая и намеренно таковой
// остаётся: это защита от случайности, а не сканер секретов.
// Файлы из патча не исключаются.
func SensitiveFiles(paths []string) []string {
	var found []string
	for _, p := range paths {
		if sensitiveName(p) {
			found = append(found, p)
		}
	}
	return found
}

// sensitiveName проверяет имя файла на очевидные признаки секрета.
func sensitiveName(path string) bool {
	base := filepath.Base(path)
	if base == ".env" || strings.HasPrefix(base, ".env.") {
		return true
	}
	for _, prefix := range []string{"id_rsa", "id_dsa", "id_ecdsa", "id_ed25519"} {
		if strings.HasPrefix(base, prefix) {
			return true
		}
	}
	for _, suffix := range []string{".pem", ".key", ".p12", ".pfx"} {
		if strings.HasSuffix(base, suffix) {
			return true
		}
	}
	return false
}
