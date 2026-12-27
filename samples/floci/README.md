# A local AWS that runs your functions

Preflight builds a design in [Floci](https://github.com/floci-io/floci), a local AWS. The one that Preflight starts itself has no
access to Docker, so a Lambda function there is a stand-in. This is a Floci of your own that can run functions.

```bash
docker compose -f samples/floci/compose.yaml up -d       # Floci on localhost:4566, its console on http://localhost:4500
docker compose -f samples/floci/compose.yaml down        # stops it; what was in it is gone
```

Then open **Settings** in Preflight, choose **Use a Floci server** and enter `http://localhost:4566`. Link code to
a Lambda function and press **Build locally**. [The fleet tracking sample](../fleet-tracking/README.md) has code for its functions.

## What it can do on your computer

To run a function, Floci has to start a container, and a program that can start containers can take over a computer. This setup
makes that harder. It does not rule it out.

| What | Why |
|---|---|
| Floci has no Docker socket. A filter passes on only the calls that Floci needs | It cannot build images, or change Docker itself |
| No folder of your computer can be put into a container | That is the easiest way from a container to your files |
| The filter is on a network of its own, with only Floci on it | A function cannot talk to it |
| The ports are open to your computer only | Whoever reaches port 4566 can start containers |
| EC2, ECS, EKS and RDS answer and start nothing. CodeBuild and Batch are off | Fewer programs that start containers |
| Versions are fixed by their digest | You get what was tried |

What is left: a program on your computer that calls port 4566 can run any image, and through Floci it can look into the other
containers you have. The filter cannot refuse a container that asks for full rights. So do not open the ports to your network, and
stop it when you do not need it.

With Docker Engine on Linux, set `DOCKER_FILTER_USER` to `65534:<id of the group docker>`.
