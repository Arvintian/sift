package store

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/Arvintian/sift/internal/model"
)

// ---------------------------------------------------------------------------
// entities
// ---------------------------------------------------------------------------

type modelEntity struct {
	ID           string `gorm:"primaryKey"`
	Name         string
	Description  string
	ModelType    string `gorm:"index"`
	Provider     string
	ModelName    string
	Config       jsonValue `gorm:"type:text"`
	Capabilities jsonValue `gorm:"type:text"`
	Status       string
	IsDefault    bool `gorm:"index"`
	IsActive     bool
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

type datasetEntity struct {
	ID              string `gorm:"primaryKey"`
	Name            string
	Description     string
	DenseModelID    string `gorm:"index"`
	SparseModelID   *string
	AnalysisModelID *string
	RerankerModelID *string
	VisionModelID   *string
	Config          jsonValue `gorm:"type:text"`
	Status          string    `gorm:"index"`
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

type documentEntity struct {
	ID          string `gorm:"primaryKey"`
	DatasetID   string `gorm:"index"`
	Title       string
	Filename    string
	FilePath    string
	FileHash    string
	FileSize    int64
	Metadata    jsonValue `gorm:"type:text"`
	Tags        jsonValue `gorm:"type:text"`
	Status      string    `gorm:"index"`
	ProgressMsg string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

type chunkEntity struct {
	ID           string `gorm:"primaryKey"`
	DocumentID   string `gorm:"index"`
	DatasetID    string `gorm:"index"`
	SectionTitle string
	Content      string `gorm:"type:longtext"`
	Seq          int
	Metadata     jsonValue `gorm:"type:text"`
}

// jsonValue stores arbitrary JSON in a TEXT column.
type jsonValue []byte

// Value implements driver.Valuer.
func (j jsonValue) Value() (any, error) {
	if j == nil {
		return nil, nil
	}
	return string(j), nil
}

// Scan implements sql.Scanner.
func (j *jsonValue) Scan(src any) error {
	switch x := src.(type) {
	case nil:
		*j = nil
	case []byte:
		*j = append((*j)[0:0], x...)
	case string:
		*j = []byte(x)
	default:
		return fmt.Errorf("jsonValue: unsupported scan type %T", src)
	}
	return nil
}

func toJSON(v any) jsonValue {
	if v == nil {
		return nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return b
}

func fromJSON(b jsonValue, dst any) {
	if len(b) == 0 {
		return
	}
	_ = json.Unmarshal(b, dst)
}

// ---------------------------------------------------------------------------
// conversions
// ---------------------------------------------------------------------------

func (e *modelEntity) toModel() *model.AIModel {
	m := &model.AIModel{
		ID: e.ID, Name: e.Name, Description: e.Description,
		ModelType: e.ModelType, Provider: e.Provider, ModelName: e.ModelName,
		Status: e.Status, IsDefault: e.IsDefault, IsActive: e.IsActive,
		CreatedAt: e.CreatedAt, UpdatedAt: e.UpdatedAt,
	}
	fromJSON(e.Config, &m.Config)
	fromJSON(e.Capabilities, &m.Capabilities)
	return m
}

func modelToEntity(m *model.AIModel) *modelEntity {
	return &modelEntity{
		ID: m.ID, Name: m.Name, Description: m.Description,
		ModelType: m.ModelType, Provider: m.Provider, ModelName: m.ModelName,
		Config: toJSON(m.Config), Capabilities: toJSON(m.Capabilities),
		Status: m.Status, IsDefault: m.IsDefault, IsActive: m.IsActive,
		CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt,
	}
}

func (e *datasetEntity) toModel() *model.Dataset {
	d := &model.Dataset{
		ID: e.ID, Name: e.Name, Description: e.Description,
		DenseModelID: e.DenseModelID, SparseModelID: e.SparseModelID,
		AnalysisModelID: e.AnalysisModelID, RerankerModelID: e.RerankerModelID,
		VisionModelID: e.VisionModelID, Status: e.Status,
		CreatedAt: e.CreatedAt, UpdatedAt: e.UpdatedAt,
	}
	fromJSON(e.Config, &d.Config)
	return d
}

func datasetToEntity(d *model.Dataset) *datasetEntity {
	return &datasetEntity{
		ID: d.ID, Name: d.Name, Description: d.Description,
		DenseModelID: d.DenseModelID, SparseModelID: d.SparseModelID,
		AnalysisModelID: d.AnalysisModelID, RerankerModelID: d.RerankerModelID,
		VisionModelID: d.VisionModelID, Config: toJSON(d.Config),
		Status: d.Status, CreatedAt: d.CreatedAt, UpdatedAt: d.UpdatedAt,
	}
}

func (e *documentEntity) toModel() *model.Document {
	doc := &model.Document{
		ID: e.ID, DatasetID: e.DatasetID, Title: e.Title, Filename: e.Filename,
		FilePath: e.FilePath, FileHash: e.FileHash, FileSize: e.FileSize,
		Status: e.Status, ProgressMsg: e.ProgressMsg,
		CreatedAt: e.CreatedAt, UpdatedAt: e.UpdatedAt,
	}
	fromJSON(e.Metadata, &doc.Metadata)
	var tags []string
	fromJSON(e.Tags, &tags)
	doc.Tags = tags
	return doc
}

func documentToEntity(doc *model.Document) *documentEntity {
	tags := doc.Tags
	if tags == nil {
		tags = []string{}
	}
	return &documentEntity{
		ID: doc.ID, DatasetID: doc.DatasetID, Title: doc.Title,
		Filename: doc.Filename, FilePath: doc.FilePath, FileHash: doc.FileHash,
		FileSize: doc.FileSize, Metadata: toJSON(doc.Metadata), Tags: toJSON(tags),
		Status: doc.Status, ProgressMsg: doc.ProgressMsg,
		CreatedAt: doc.CreatedAt, UpdatedAt: doc.UpdatedAt,
	}
}

func (e *chunkEntity) toModel() model.Chunk {
	c := model.Chunk{
		ID: e.ID, DocumentID: e.DocumentID, DatasetID: e.DatasetID,
		SectionTitle: e.SectionTitle, Content: e.Content, Seq: e.Seq,
	}
	fromJSON(e.Metadata, &c.Metadata)
	return c
}
