package mq

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/go-taas/go-taas/pkg/config"
	"github.com/go-taas/go-taas/pkg/logger"
)

// NewClient builds a Client from configuration. An unknown driver is an
// error: silently falling back would hide deployment mistakes.
func NewClient(cfg *config.MQConfig) (Client, error) {
	switch strings.ToLower(cfg.Driver) {
	case "rabbitmq":
		return newRabbitMQClient(cfg)
	case "", "fake":
		// Explicit "fake" (or empty driver) keeps local development and
		// unit tests working without a broker.
		return NewFake(), nil
	default:
		return nil, fmt.Errorf("mq: unsupported driver %q", cfg.Driver)
	}
}

// amqpConn and amqpChannel are the minimal broker surfaces the client
// depends on. They are satisfied by *amqp.Connection / *amqp.Channel and
// by the in-memory fake used in unit tests.
type amqpConn interface {
	Channel() (amqpChannel, error)
	Close() error
	IsClosed() bool
}

type amqpChannel interface {
	ExchangeDeclare(name, kind string, durable, autoDelete, internal, noWait bool, args amqp.Table) error
	QueueDeclare(name string, durable, autoDelete, exclusive, noWait bool, args amqp.Table) (amqp.Queue, error)
	QueueBind(name, key, exchange string, noWait bool, args amqp.Table) error
	Consume(queue, consumer string, autoAck, exclusive, noLocal, noWait bool, args amqp.Table) (<-chan amqp.Delivery, error)
	Qos(prefetchCount, prefetchSize int, global bool) error
	PublishWithContext(ctx context.Context, exchange, key string, mandatory, immediate bool, msg amqp.Publishing) error
	Close() error
}

// realConn adapts *amqp.Connection to amqpConn.
type realConn struct{ *amqp.Connection }

func (c realConn) Channel() (amqpChannel, error) {
	ch, err := c.Connection.Channel()
	if err != nil {
		return nil, err
	}
	return realChannel{ch}, nil
}

// realChannel adapts *amqp.Channel to amqpChannel.
type realChannel struct{ *amqp.Channel }

// dialFunc opens a broker connection. It is a package variable so tests can
// inject a fake broker.
var dialFunc = func(url string) (amqpConn, error) {
	conn, err := amqp.Dial(url)
	if err != nil {
		return nil, err
	}
	return realConn{conn}, nil
}

// rabbitMQClient implements Client over a RabbitMQ broker. Subjects map to
// a topic exchange + routing key; the namespace prefixes the exchange name
// so environments sharing one broker never see each other's traffic.
type rabbitMQClient struct {
	url       string
	namespace string

	mu     sync.Mutex
	conn   amqpConn
	closed bool
}

func newRabbitMQClient(cfg *config.MQConfig) (*rabbitMQClient, error) {
	if cfg.URL == "" {
		return nil, fmt.Errorf("mq: rabbitmq url is empty")
	}
	return &rabbitMQClient{url: cfg.URL, namespace: cfg.Namespace}, nil
}

// exchange returns the namespaced topic exchange name.
func (c *rabbitMQClient) exchange() string {
	if c.namespace == "" {
		return "taas"
	}
	return c.namespace
}

// connect opens (or reopens) the connection and declares the topic
// exchange. It is safe to call concurrently; the caller holds c.mu.
func (c *rabbitMQClient) connect() error {
	if c.conn != nil && !c.conn.IsClosed() {
		return nil
	}
	conn, err := dialFunc(c.url)
	if err != nil {
		return fmt.Errorf("mq: connect rabbitmq %s: %w", c.url, err)
	}
	ch, err := conn.Channel()
	if err != nil {
		_ = conn.Close()
		return fmt.Errorf("mq: open channel: %w", err)
	}
	defer func() { _ = ch.Close() }()
	if err := ch.ExchangeDeclare(
		c.exchange(),
		"topic",
		true,  // durable
		false, // auto-delete
		false, // internal
		false, // no-wait
		nil,
	); err != nil {
		_ = conn.Close()
		return fmt.Errorf("mq: declare exchange %s: %w", c.exchange(), err)
	}
	c.conn = conn
	return nil
}

// Publish sends a message to the topic exchange with the subject as the
// routing key. It reconnects on a stale channel.
func (c *rabbitMQClient) Publish(ctx context.Context, subject string, body []byte, headers map[string]string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return fmt.Errorf("mq: rabbitmq client closed")
	}
	if err := c.connect(); err != nil {
		return err
	}
	ch, err := c.conn.Channel()
	if err != nil {
		return fmt.Errorf("mq: open publish channel: %w", err)
	}
	defer func() { _ = ch.Close() }()

	table := amqp.Table{}
	for k, v := range headers {
		table[k] = v
	}
	return ch.PublishWithContext(
		ctx,
		c.exchange(),
		subject,
		false, // mandatory
		false, // immediate
		amqp.Publishing{
			ContentType:  "application/octet-stream",
			Body:         body,
			Headers:      table,
			DeliveryMode: amqp.Persistent,
			Timestamp:    time.Now(),
		},
	)
}

// Subscribe declares a per-consumer queue, binds it to the topic exchange
// with the subject as the binding key, and consumes until ctx is cancelled.
// It reconnects forever so the consumer survives broker restarts.
func (c *rabbitMQClient) Subscribe(ctx context.Context, subject string, handler Handler) error {
	return c.subscribeLoop(ctx, subscription{subject: subject}, handler)
}

// SubscribeInGroup binds a queue named after the group, so every group
// receives every message on the subject.
func (c *rabbitMQClient) SubscribeInGroup(ctx context.Context, subject, group string, handler Handler) error {
	return c.subscribeLoop(ctx, subscription{subject: subject, group: group}, handler)
}

// SubscribeDurable binds a durable queue: the queue and its messages outlive
// the consumer, so a consumer that is briefly absent (a leader-election
// handover, a rolling restart, a broker restart) does not lose the events
// published meanwhile.
//
// The durable queue gets its own name so it never re-declares an existing
// non-durable queue with different arguments — the broker treats that as an
// inequivalent declaration and refuses it.
func (c *rabbitMQClient) SubscribeDurable(ctx context.Context, subject, group string, handler Handler) error {
	return c.subscribeLoop(ctx, subscription{subject: subject, group: group, durable: true}, handler)
}

// subscription is one consumer's queue identity.
type subscription struct {
	subject string
	group   string
	durable bool
}

// queueName derives the queue name from the subject and consumer group.
// Durable queues live under a distinct prefix so they never collide with the
// non-durable queues the other components declare.
func (s subscription) queueName() string {
	prefix := "taas."
	if s.durable {
		prefix = "taas.durable."
	}
	name := prefix + s.subject
	if s.group != "" {
		name += "." + s.group
	}
	return name
}

// durableQueueExpiry is how long an abandoned durable queue is kept. A queue
// with no consumers expires after this window, bounding the storage a
// component that is uninstalled (or down for weeks) leaves behind while still
// covering any realistic failover and restart.
const durableQueueExpiry = 7 * 24 * 60 * 60 * 1000 // 7 days in milliseconds

// subscribeLoop reconnects until ctx ends.
func (c *rabbitMQClient) subscribeLoop(ctx context.Context, sub subscription, handler Handler) error {
	for {
		if err := c.subscribeOnce(ctx, sub, handler); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			logger.S().Warnw("mq: rabbitmq consumer loop error, retrying", "subject", sub.subject, "err", err)
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(2 * time.Second):
			}
			continue
		}
		return nil
	}
}

func (c *rabbitMQClient) subscribeOnce(ctx context.Context, sub subscription, handler Handler) error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return fmt.Errorf("mq: rabbitmq client closed")
	}
	if err := c.connect(); err != nil {
		c.mu.Unlock()
		return err
	}
	conn := c.conn
	c.mu.Unlock()

	ch, err := conn.Channel()
	if err != nil {
		return fmt.Errorf("mq: open consume channel: %w", err)
	}
	defer func() { _ = ch.Close() }()

	// A per-consumer queue. The name is derived from the subject and the
	// consumer group so a reconnect re-binds the same queue.
	//
	// The group is not cosmetic: two independent consumers on one queue get
	// *different* messages (the broker round-robins), which silently halves
	// both. Metering and billing both consume metering.events, and with a
	// shared queue about half of all usage events produced a voucher while the
	// other half produced only a billing line.
	//
	// Durable queues (desired-state subjects) are the exception: they must
	// survive the consumer, so they are declared durable and not auto-delete.
	// The other components keep the lighter auto-delete queue.
	queueArgs := amqp.Table(nil)
	if sub.durable {
		queueArgs = amqp.Table{"x-expires": int64(durableQueueExpiry)}
	}
	q, err := ch.QueueDeclare(
		sub.queueName(),
		sub.durable,  // durable
		!sub.durable, // auto-delete
		false,        // exclusive
		false,        // no-wait
		queueArgs,
	)
	if err != nil {
		return fmt.Errorf("mq: declare queue: %w", err)
	}
	if err := ch.QueueBind(q.Name, sub.subject, c.exchange(), false, nil); err != nil {
		return fmt.Errorf("mq: bind queue %s to %s: %w", q.Name, sub.subject, err)
	}

	// Bound the unacked window: without a QoS limit the broker hands the
	// whole backlog to this consumer, so one slow handler leaves every
	// queued message unacked (and invisible to a queue purge) instead of
	// leaving them available for another consumer.
	if err := ch.Qos(1, 0, false); err != nil {
		return fmt.Errorf("mq: set prefetch for %s: %w", sub.subject, err)
	}

	deliveries, err := ch.Consume(
		q.Name,
		"",    // auto-generated consumer tag
		false, // auto-ack off; we ack explicitly after a successful handler
		false, // exclusive
		false, // no-local
		false, // no-wait
		nil,
	)
	if err != nil {
		return fmt.Errorf("mq: consume %s: %w", q.Name, err)
	}

	for {
		select {
		case <-ctx.Done():
			return nil
		case d, ok := <-deliveries:
			if !ok {
				// Channel closed (broker restart); reconnect.
				return fmt.Errorf("mq: consume channel closed for %s", sub.subject)
			}
			headers := make(map[string]string, len(d.Headers))
			for k, v := range d.Headers {
				if s, ok := v.(string); ok {
					headers[k] = s
				} else {
					headers[k] = fmt.Sprintf("%v", v)
				}
			}
			msg := Message{
				Subject:   sub.subject,
				Body:      d.Body,
				Headers:   headers,
				Timestamp: d.Timestamp,
			}
			if err := handler(msg); err != nil {
				logger.S().Warnw("mq: handler error", "subject", sub.subject, "err", err)
				if IsPermanent(err) {
					// Reject without requeue: the message can never
					// succeed.
					_ = d.Nack(false, false)
				} else {
					// Requeue for broker-level retry.
					_ = d.Nack(false, true)
				}
			} else {
				_ = d.Ack(false)
			}
		}
	}
}

// Close closes the underlying connection.
func (c *rabbitMQClient) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	c.closed = true
	if c.conn != nil && !c.conn.IsClosed() {
		return c.conn.Close()
	}
	return nil
}
