# The base image of AWS for functions in Python. https://docs.aws.amazon.com/lambda/latest/dg/python-image.html lists 3.10 to
# 3.15 on 2026-12-27; all parts of this sample use 3.14.
FROM public.ecr.aws/lambda/python:3.14

# The three functions share the layers down to here, so the libraries are installed and stored once.
COPY requirements.txt ${LAMBDA_TASK_ROOT}/
RUN pip install --no-cache-dir --requirement ${LAMBDA_TASK_ROOT}/requirements.txt --target ${LAMBDA_TASK_ROOT}

COPY shared/fleet.py position-writer/app.py ${LAMBDA_TASK_ROOT}/

# Lambda has a user of its own for the code. Anywhere else the container would run as root without this line.
USER 10001:10001
CMD ["app.handler"]
