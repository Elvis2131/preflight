import requests

PAYMENTS_URL = "https://payments.internal.example/charge"


def charge(order_id, amount):
    # Charge the customer through the payments service.
    resp = requests.post(PAYMENTS_URL, json={"order": order_id, "amount": amount})
    resp.raise_for_status()
    return resp.json()
