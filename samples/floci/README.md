# A local AWS that runs your functions

Preflight builds a design in [Floci](https://github.com/floci-io/floci), a local AWS. The one that Preflight starts itself has no
access to Docker, so a Lambda function there is a stand-in. This is a Floci of your own that can run functions.

```bash
docker compose -f samples/floci/compose.yaml up -d       # Floci on localhost:4566, its console on http://localhost:4500
docker compose -f samples/floci/compose.yaml down -v     # stops it; what was in it is gone
```

Then open **Settings** in Preflight, choose **Use a Floci server** and enter `http://localhost:4566`. Link code to
a Lambda function and press **Build locally**. [The fleet tracking sample](../fleet-tracking/README.md) has code for its functions.

## What it can do on your computer

To run a function, Floci has to start a container, and a program that can start containers can take over a computer. This setup
makes that harder. It does not rule it out.

| What | Why |
|---|---|
| Floci has no Docker socket. A filter passes on the calls that running a function takes, and no others | It cannot build images, make networks or change Docker itself |
| No folder of your computer can be put into a container | That is the easiest way from a container to your files |
| The filter is on a network of its own, with only Floci on it | A function cannot talk to it |
| The ports are open to your computer only | Whoever reaches port 4566 can start containers |
| Only functions and caches start containers. The other services that would do so answer and have nothing behind the answer (EC2, ECS, EKS, RDS, OpenSearch, Athena and more), or are off (CodeBuild, Batch, SageMaker and more) | Some of them open a port to your whole network or ask for full rights. An Athena query succeeds here with an empty result |
| The versions of the three programs in this file are fixed by their digest | You get what was tried |

What is left: whatever can call port 4566 can run any image, and through Floci it can look into the other containers you have. That is
every program on your computer, the code of every function, and a web page that is open in your browser: Floci asks for no password.
The filter cannot refuse a container that asks for full rights. So do not open the ports to your network, and stop it when you do not
need it.

This was tried with Docker Desktop on macOS, and not yet with Docker Engine on Linux. There, set `DOCKER_FILTER_USER` to
`65534:<id of the group docker>`. If you also link code that runs as a container, as the fleet tracking sample does, add
`172.17.0.1:4566:4566`, the address of Docker's bridge, to the ports of `floci`. Every container on your computer can then call it.
