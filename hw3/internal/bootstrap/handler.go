package bootstrap

import (
	"fmt"
	"net/http"

	"go.uber.org/dig"
)

// Handler собирает обработчик и его зависимости при запуске одного сервиса.
func Handler(constructors ...any) (http.Handler, error) {
	container := dig.New()
	for _, constructor := range constructors {
		if err := container.Provide(constructor); err != nil {
			return nil, fmt.Errorf("register dependencies: %w", err)
		}
	}
	var handler http.Handler
	if err := container.Invoke(func(resolved http.Handler) { handler = resolved }); err != nil {
		return nil, fmt.Errorf("initialize HTTP handler: %w", err)
	}
	return handler, nil
}
