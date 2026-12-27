create table orders (
  id bigint generated always as identity primary key,
  user_id uuid not null,
  total numeric not null
);
alter table orders enable row level security;
create policy "own orders" on orders for select using ((select auth.uid()) = user_id);

create table coupons (code text primary key, discount int not null);
