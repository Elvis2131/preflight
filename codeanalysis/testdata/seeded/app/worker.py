import time

from app.client import charge


def process(order):
    # Keep trying until the payment goes through.
    while True:
        try:
            return charge(order["id"], order["amount"])
        except Exception:
            time.sleep(1)
