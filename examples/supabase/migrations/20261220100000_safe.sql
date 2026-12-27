-- Safe versions: a constant default, and a constraint that is not checked yet.
alter table orders add column currency text not null default 'INR';
alter table orders add constraint currency_len check (length(currency) = 3) not valid;

-- migrasafe:ignore drop-data column was never used
alter table orders drop column if exists legacy_note;
