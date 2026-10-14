from app.db import engine


def order_totals(customer_id):
    with engine.connect() as conn:
        rows = conn.execute(
            "SELECT o.id, SUM(i.price * i.qty) FROM orders o JOIN items i ON i.order_id = o.id "
            "WHERE o.customer_id = %s GROUP BY o.id",
            (customer_id,),
        ).fetchall()
    return [total for _, total in rows]
