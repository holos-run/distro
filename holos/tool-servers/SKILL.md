---
name: tool-servers
description: Run a tool server (MCP) in a project with ToolHive, behind a proxy that checks who may call each tool. Use it when a person wants a tool server for the agents or the people of a project.
---

# Tool servers

A tool server is an `MCPServer` of ToolHive in the project's namespace. ToolHive runs a
proxy in front of it, which checks the token of each caller and the policy for each tool.

This capability is being tried. When an owner turns it on, ToolHive gets its rights in
the project in about a minute. The people of a project cannot write a tool server
yet: the platform team writes it. Do not try to make one with kubectl, since it is refused.

## Ask the platform team for one

Tell the person to ask the platform team, and to say:

- the project;
- the image of the tool server, and the port on which it serves MCP over HTTP;
- which agents or people may call which of its tools.

## What the owners should know

- ToolHive's operator can read and change the Secrets, the roles and the workloads of a
  project that has tool servers turned on.
- When an owner turns it off, the tool servers of the project go on, and nobody can make
  or change one. ToolHive keeps its rights until the project is deleted.
- No other workload may run as a ServiceAccount whose name ends in `-proxy-runner`. Those
  are for the proxies.
