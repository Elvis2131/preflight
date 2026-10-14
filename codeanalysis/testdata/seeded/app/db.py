from sqlalchemy import create_engine

# One engine for the whole service.
engine = create_engine(
    "postgresql://app@db.internal.example/orders",
    pool_size=500,
    max_overflow=1000,
)
