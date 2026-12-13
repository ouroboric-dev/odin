# Brief: hello greets a name

Example Studio's tool `hello` (the leaf `tools/hello`) greets the world. It should greet a person by name too.

- `hello NAME` prints `Hello, NAME!` and exits 0.
- `hello` with no argument still prints `Hello, world!` and exits 0.
- Two arguments or more are refused, as any argument is today: the usage on standard error, and exit code 2.
- The leaf's README says so, under Usage.

Nothing else changes: no flag, no other command, no new dependency.
