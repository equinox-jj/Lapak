-- +goose Up
-- Where the customer pays. A retry of the same request returns it again.
ALTER TABLE payments ADD COLUMN payment_url text;

-- refunded: the money arrived too late or twice, so it goes back. The progress is
-- in refunds.
ALTER TABLE payments DROP CONSTRAINT payments_status_check;
ALTER TABLE payments ADD CONSTRAINT payments_status_check
  CHECK (status IN ('pending','succeeded','failed','expired','refunded'));

-- Why an event was not used and someone must look at it, such as a wrong amount.
ALTER TABLE payment_webhook_events ADD COLUMN problem text;

-- +goose Down
ALTER TABLE payment_webhook_events DROP COLUMN problem;
UPDATE payments SET status = 'failed' WHERE status = 'refunded';
ALTER TABLE payments DROP CONSTRAINT payments_status_check;
ALTER TABLE payments ADD CONSTRAINT payments_status_check
  CHECK (status IN ('pending','succeeded','failed','expired'));
ALTER TABLE payments DROP COLUMN payment_url;
