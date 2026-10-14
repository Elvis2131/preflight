from app.db import engine


def order_totals(customer_id):
    totals = []
    with engine.connect() as conn:
        orders = conn.execute("SELECT id FROM orders WHERE customer_id = %s", (customer_id,)).fetchall()
        for order in orders:
            items = conn.execute("SELECT price, qty FROM items WHERE order_id = %s", (order[0],)).fetchall()
            totals.append(sum(price * qty for price, qty in items))
    return totals
