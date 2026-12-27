alter table orders
  add column status text not null,
  drop column total;
create index orders_user_idx on orders (user_id);
create policy "edit orders" on orders for update to authenticated using (true);
