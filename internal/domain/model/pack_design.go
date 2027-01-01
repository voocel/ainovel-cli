package model

// PackBrief 只向模型提供作者的要求和按序编号的材料。
type PackBrief struct {
	ID         string    `json:"-"`
	Brief      string    `json:"brief"`
	Sources    []string  `json:"sources"`
	Techniques []string  `json:"techniques,omitempty"`
	Book       *PackBook `json:"-"`
}

// PackBook 只在长篇模式下使用，正文与本地路径均不进入汇总请求。
type PackBook struct {
	Headings int           `json:"headings"`
	Sections []PackSection `json:"sections"`
	CacheDir string        `json:"-"`
	Progress func(string)  `json:"-"`
}

type PackSection struct {
	Chapter int    `json:"chapter"`
	Heading string `json:"heading,omitempty"`
	Part    int    `json:"part"`
	Line    int    `json:"line"`
	Column  int    `json:"column"`
	Runes   int    `json:"runes"`
	Text    string `json:"-"`
}

// 每组汇总相邻章节。层级随篇幅增长，不截断章节。
const PackStudyGroup = 16

func (book PackBook) Calls() int {
	n := len(book.Sections)
	total := n + 1
	for n > 1 {
		n = (n + PackStudyGroup - 1) / PackStudyGroup
		total += n
	}
	return total
}

// PackObservation 仅供作者核对，不并入创作包或后续写作上下文。
type PackObservation struct {
	Chapter int    `json:"chapter,omitempty"`
	Heading string `json:"heading,omitempty"`
	Part    int    `json:"part,omitempty"`
	Column  int    `json:"column,omitempty"`
	Source  int    `json:"source"`
	Line    int    `json:"line"`
	Lesson  string `json:"lesson"`
}

type PackInsight struct {
	Technique string `json:"technique"`
	Evidence  []int  `json:"evidence"` // 从 1 开始，指向原始观察记录。
}

type PackDesign struct {
	Insights     []PackInsight     `json:"insights,omitempty"`
	Manifest     PackManifest      `json:"manifest"`
	Observations []PackObservation `json:"observations,omitempty"`
}

type PackSample struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Thinking string `json:"thinking,omitempty"`
	Text     string `json:"text"`
	Usage    Usage  `json:"usage"`
}
