FROM python:3.14.11-alpine3.25

WORKDIR /app
# The containers of this sample share the layers down to here, so the libraries are installed and stored once.
COPY requirements.txt ./
RUN pip install --no-cache-dir --requirement requirements.txt

COPY shared/ trips/driving.py trips/app.py ./

USER 10001:10001
CMD ["python", "app.py"]
