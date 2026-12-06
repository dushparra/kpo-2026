package disk

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

type Directory struct{ path string }

func Open(path string) (Directory, error) {
	return Directory{path: path}, os.MkdirAll(path, 0o750)
}

func (d Directory) Read(name string) ([]byte, error) {
	return os.ReadFile(filepath.Join(d.path, name))
}

// Create публикует файл целиком и возвращает false, если это имя уже занято.
func (d Directory) Create(name string, data []byte) (bool, error) {
	file, err := os.CreateTemp(d.path, ".writing-*")
	if err != nil {
		return false, err
	}
	defer os.Remove(file.Name())

	_, writeErr := file.Write(data)
	var syncErr error
	if writeErr == nil {
		syncErr = file.Sync()
	}
	if err := errors.Join(writeErr, syncErr, file.Close()); err != nil {
		return false, err
	}
	// Жёсткая ссылка даёт файлу итоговое имя, только если оно свободно.
	if err := os.Link(file.Name(), filepath.Join(d.path, name)); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return false, nil
		}
		return false, err
	}

	dir, err := os.Open(d.path)
	if err != nil {
		return true, err
	}
	return true, errors.Join(dir.Sync(), dir.Close())
}

func CreateJSON[T any](d Directory, name string, value T) (bool, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return false, err
	}
	return d.Create(name, data)
}

func ReadJSON[T any](d Directory, name string) (T, error) {
	var value T
	data, err := d.Read(name)
	if err != nil {
		return value, err
	}
	return value, json.Unmarshal(data, &value)
}

func ListJSON[T any](d Directory, match func(string) bool) ([]T, error) {
	entries, err := os.ReadDir(d.path)
	if err != nil {
		return nil, err
	}
	values := make([]T, 0)
	for _, entry := range entries {
		if entry.IsDir() || !match(entry.Name()) {
			continue
		}
		value, err := ReadJSON[T](d, entry.Name())
		if err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, nil
}
