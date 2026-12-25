# AgentFlow on several computers

Each computer that runs AgentFlow is a node. Nodes share their settings, their accounts (homes) and their
work. Every node's pages show and control all of them. A node on its own needs none of this: leave
**Work with other nodes** off.

Only pair computers you trust, on a network you trust. A paired node may see every project, take any build and
open any seat's terminal.

## Prepare a computer

1. Install what the [guide](../guides/agentflow.md#requirements) asks for, and the programs of the accounts it will
   use, such as `freebuff` or `claude`.
2. Keep its clock right with a time service such as `chrony`. Nodes judge by the time who has gone silent.
3. Run the terminal service next to the server, as the same user. Seats live in it, and keep running while the
   server restarts. On Linux:

   ```ini
   # /etc/systemd/system/termd.service
   [Unit]
   Description=Terminal service
   After=network-online.target

   [Service]
   User=YOU
   WorkingDirectory=/opt/unified-webapp
   ExecStart=/opt/unified-webapp/bin/termd -socket-path /opt/unified-webapp/data/termsvc/termd.sock -homes-root /opt/unified-webapp/data/termsvc/homes
   Restart=always

   [Install]
   WantedBy=multi-user.target
   ```

4. Give it an `https` address that the other nodes can reach. Pairing sends the keys of your providers across, so AF
   asks before it uses plain `http`. Behind a proxy, keep the `Host` header and allow long-lived connections: the
   terminals need them. For HAProxy that is `timeout tunnel 1h`.

## Add it

1. On a node you have, open **Nodes** and press **Add a node**. Give the new computer's name. You get a code, good
   for ten minutes.
2. On the new computer, open **Nodes** and press **Join with a code**.

The new node takes over the shared settings and the providers with their keys. Providers that only it has are
added for all. It gets to know the other nodes by itself.

What describes one computer stays its own: its name, its rank, its paths, how much it may run at once and what it
cleans up. Sign-ins stay too. A home has to be signed in once on each computer that uses it. Its seats open after
that. A sign-in with an account that another node uses is refused.

Keep AgentFlow at the same version on all nodes.

## Homes

A home, with all its seats, works on one node at a time. Drag it to another node on the **Nodes** page. Its
running jobs finish first, or stop now if you say so.

One node leads and settles where each home belongs. It is the one with the highest rank that answers. The arrow
on a node lets it lead.

- A node that hears no other for four hours closes its homes, because another node may use them by then.
- The leader gives the homes of a silent node away a little later, never earlier.
- **Take it now** does not wait. Use it only when you know that the silent node is off: two computers in one
  account at once can get the account closed.

These times are settings: `node_silence`, `home_grace` and `home_release`.

## Builds

The build page has a button to build on another computer. The project goes along by itself: the other node keeps a
copy in its folder for copies (`copies_folder`, normally `~/agentflow-projects`). A project you have set up there
yourself is used as it is.

The build page shows how it goes, wherever it runs: its files, its tasks and its log come from the node that builds.
The finished work comes home by itself, and is checked, merged and released where the project lives. Work that changed
a file no task names is not taken. **Bring it back** ends the loan early. If the other node does not answer, the
build goes on here from where it left.

## Rest and removal

- **Drain** lets a node finish what runs and start nothing new, for example before you switch it off.
- The bin on a node removes it from all the others. It can be added again later.
