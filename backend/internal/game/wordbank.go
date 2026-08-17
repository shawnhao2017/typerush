package game

import (
	"fmt"
	"os"
	"regexp"
	"strings"
)

var validWord = regexp.MustCompile(`^[a-z]{3,12}$`)
var sourceBlock = regexp.MustCompile("(?s)`([^`]*)`")

type WordBank struct {
	Short  []string
	Medium []string
	Long   []string
	All    []string
}

func LoadWordBank(path string) (WordBank, error) {
	var bank WordBank
	body, err := os.ReadFile(path)
	if err != nil {
		return bank, fmt.Errorf("read word bank: %w", err)
	}
	source := string(body)
	start := strings.Index(source, "const WORD_SOURCES = [")
	end := strings.Index(source, `].join(" ");`)
	if start < 0 || end <= start {
		return bank, fmt.Errorf("word bank source markers not found")
	}
	seen := make(map[string]struct{})
	for _, match := range sourceBlock.FindAllStringSubmatch(source[start:end], -1) {
		for _, candidate := range strings.Fields(strings.ToLower(match[1])) {
			if !validWord.MatchString(candidate) {
				continue
			}
			if _, exists := seen[candidate]; exists {
				continue
			}
			seen[candidate] = struct{}{}
			bank.All = append(bank.All, candidate)
			switch {
			case len(candidate) <= 4:
				bank.Short = append(bank.Short, candidate)
			case len(candidate) <= 7:
				bank.Medium = append(bank.Medium, candidate)
			default:
				bank.Long = append(bank.Long, candidate)
			}
		}
	}
	if len(bank.Short) == 0 || len(bank.Medium) == 0 || len(bank.Long) == 0 {
		return bank, fmt.Errorf("word bank did not contain all length bands")
	}
	return bank, nil
}
