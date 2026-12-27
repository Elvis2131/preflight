FROM python:3.14.11-alpine3.25

WORKDIR /app
# The containers of this sample share the layers down to here, so the libraries are installed and stored once.
COPY requirements.txt ./
RUN pip install --no-cache-dir --requirement requirements.txt

COPY shared/ fleet-services/app.py fleet-services/live.py ./
COPY fleet-services/page/ page/

USER 10001:10001
EXPOSE 8080
CMD ["python", "app.py"]
