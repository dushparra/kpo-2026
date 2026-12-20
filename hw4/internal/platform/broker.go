package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/dushparra/kpo-2026/hw4/internal/contract"
	"github.com/dushparra/kpo-2026/hw4/internal/value"
	"github.com/jackc/pgx/v5/pgxpool"
	amqp "github.com/rabbitmq/amqp091-go"
)

type rabbitPublisher struct {
	channel *amqp.Channel
	returns <-chan amqp.Return
}

func (publisher rabbitPublisher) Publish(ctx context.Context, event contract.Event) error {
	body, err := json.Marshal(event)
	if err != nil {
		return err
	}
	confirmation, err := publisher.channel.PublishWithDeferredConfirmWithContext(ctx, "", event.Queue(), true, false, amqp.Publishing{
		ContentType: "application/json", DeliveryMode: amqp.Persistent, MessageId: event.MessageID, CorrelationId: event.CorrelationID, Timestamp: event.OccurredAt, Type: event.Type, Body: body,
	})
	if err != nil {
		return err
	}
	ack, err := confirmation.WaitContext(ctx)
	if err != nil {
		return err
	}
	if !ack {
		return errors.New("broker rejected publication")
	}
	select {
	case returned := <-publisher.returns:
		return fmt.Errorf("unroutable message: %s", returned.ReplyText)
	default:
		return nil
	}
}

func RunBroker(ctx context.Context, pool *pgxpool.Pool, url, kind, queue string) {
	for ctx.Err() == nil {
		if err := brokerSession(ctx, pool, url, kind, queue); err != nil && ctx.Err() == nil {
			slog.Error("broker disconnected", "error", err)
		}
		if !Pause(ctx, time.Second) {
			return
		}
	}
}

func brokerSession(ctx context.Context, pool *pgxpool.Pool, url, kind, queue string) error {
	connection, err := amqp.DialConfig(url, amqp.Config{Heartbeat: 5 * time.Second, Dial: amqp.DefaultDial(3 * time.Second)})
	if err != nil {
		return err
	}
	defer func() { _ = connection.CloseDeadline(time.Now().Add(2 * time.Second)) }()
	publish, err := connection.Channel()
	if err != nil {
		return err
	}
	for _, name := range []string{contract.RequestsQueue, contract.ResultsQueue} {
		if _, err = publish.QueueDeclare(name+".dead", true, false, false, false, nil); err != nil {
			return err
		}
		if _, err = publish.QueueDeclare(name, true, false, false, false, amqp.Table{"x-dead-letter-exchange": "", "x-dead-letter-routing-key": name + ".dead"}); err != nil {
			return err
		}
	}
	if err = publish.Confirm(false); err != nil {
		return err
	}
	publisher := rabbitPublisher{publish, publish.NotifyReturn(make(chan amqp.Return, 1))}
	consume, err := connection.Channel()
	if err != nil {
		return err
	}
	if err = consume.Qos(16, 0, false); err != nil {
		return err
	}
	messages, err := consume.Consume(queue, "", false, false, false, false, nil)
	if err != nil {
		return err
	}
	closed := connection.NotifyClose(make(chan *amqp.Error, 1))
	publishClosed := publish.NotifyClose(make(chan *amqp.Error, 1))
	ctx, cancel := context.WithCancel(ctx)
	var workers sync.WaitGroup
	workers.Go(func() {
		Loop(ctx, "outbox", func(ctx context.Context) (bool, error) { return RelayOnce(ctx, pool, publisher) })
	})
	defer func() {
		cancel()
		workers.Wait()
	}()
	slog.Info("broker connected", "queue", queue)
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-closed:
			return fmt.Errorf("connection closed: %v", err)
		case err := <-publishClosed:
			return fmt.Errorf("publisher closed: %v", err)
		case delivery, ok := <-messages:
			if !ok {
				return errors.New("consumer channel closed")
			}
			event, err := contract.Decode(delivery.Body, kind)
			if err == nil {
				err = Receive(ctx, pool, event)
			}
			if errors.Is(err, value.ErrInvalid) || errors.Is(err, value.ErrConflict) {
				slog.Error("message rejected", "message_id", delivery.MessageId, "error", err)
				if err = delivery.Reject(false); err != nil {
					return err
				}
				continue
			}
			if err != nil {
				return err
			} // Закрытие соединения вернёт неподтверждённое сообщение в очередь.
			if err = delivery.Ack(false); err != nil {
				return err
			}
		}
	}
}
