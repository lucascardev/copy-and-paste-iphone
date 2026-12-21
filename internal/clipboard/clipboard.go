package clipboard

type Kind string

const (
	KindEmpty Kind = "empty"
	KindText  Kind = "text"
	KindImage Kind = "image"
	KindFile  Kind = "file"
)

type Item struct {
	Kind     Kind
	Data     []byte
	MimeType string
	Filename string
}

type Backend interface {
	Name() string
	Ready() bool
	MissingHint() string
	Read() (Item, error)
	WriteText(text string) error
	WriteImage(data []byte, mimeType string) error
	WriteFile(filePath string) error
}
