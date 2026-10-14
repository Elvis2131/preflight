from sqlalchemy import create_engine

# The database allows 100 connections and four copies of this service run: 10 + 5 each.
engine = create_engine(
    "postgresql://app@db.internal.example/orders",
    pool_size=10,
    max_overflow=5,
    pool_timeout=5,
)
