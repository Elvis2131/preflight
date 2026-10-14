import random
import time

import pybreaker
import requests

PAYMENTS_URL = "https://payments.internal.example/charge"
breaker = pybreaker.CircuitBreaker(fail_max=5, reset_timeout=30)


@breaker
def _post(order_id, amount):
    resp = requests.post(PAYMENTS_URL, json={"order": order_id, "amount": amount}, timeout=(2, 5))
    resp.raise_for_status()
    return resp.json()


def charge(order_id, amount, attempts=4):
    # Retry with exponential backoff and full jitter, a few times only.
    for attempt in range(attempts):
        try:
            return _post(order_id, amount)
        except pybreaker.CircuitBreakerError:
            raise
        except Exception:
            if attempt == attempts - 1:
                raise
            time.sleep(random.uniform(0, min(8, 0.2 * 2 ** attempt)))
