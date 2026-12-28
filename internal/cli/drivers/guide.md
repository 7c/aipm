# A driver of your own

The vault knows MySQL, MariaDB, PostgreSQL, Redis, Valkey and Linux servers. For everything else that can make accounts by a program, you write a driver: one file that can be executed, in any language. The vault starts it for each question, gives it the question as JSON on its input, and reads the answer as JSON from its output.

`aipm vault driver example > rabbitmq.py` writes one to begin with. It works with a real RabbitMQ.

## What you get for it

You only write what is done at the service. The vault does all the rest: the forms on its page, the approval, the time limit, the log. It also makes the ceiling from what you say about the rights, and holds every package to it. A mistake in your driver cannot offer more than the ceiling allows. It can still give more at the service than it says, so look twice at `create`.

## The questions

Every question has `protocol` (1), `do`, and `seconds`: how long the driver has before it is stopped. All but the first have `address` and `login`, the admin login with the fields that you asked for.

| `do` | What else is in the question | What to do, and the answer |
|---|---|---|
| `describe` | | Say what this driver is for, see below. The vault asks once, when it starts |
| `check` | | Sign in, and see whether this login can do what the driver needs. `{}` |
| `create` | `account`, `password`, `rights`, `until` | Make this account with this password and these rights. `{}`, or `{"login": {…}}` |
| `end` | `account`, `rights` | Remove the account, cut its connections, and look whether both are gone. `{}`, also when it was not there |
| `list` | | `{"accounts": [{"name": "aipm_shop_k3f", "connections": 2}]}`: all whose names begin with `aipm_`, and `[]` when there is none |
| `renew` | `password` | Give the admin account this new password. `{}`. Only asked when you said `renews` |

When something goes wrong, answer `{"problem": "RabbitMQ does not take this login"}`. The human reads that sentence. Never put a password into it. A driver that ends with another exit status than 0 has failed, whatever it answered.

- `account` begins with `aipm_`, is at most 32 characters long, and has only small letters, numbers and `_`. Touch no account that begins with anything else.
- `password` is random, 32 characters long, and has only letters, numbers and `_`.
- `until` is when the access ends, such as `2027-01-02T01:04:05Z`. Hand it on when the service can end an account by itself. The vault asks for the end in any case.
- `create` may be stopped halfway. The vault then asks for `end`, so `end` has to cope with an account that is only half there.
- After `end` the vault asks for `list`, and believes that the account is gone only when it is not listed any more.
- When something of the account stays that your driver cannot clear away, `end` answers `{"stays": "Its queue shop.new is still there, with 3 messages"}` instead of `{}`. The access is over then, and the human sees that sentence until they say that they have seen to it.

**What the project gets.** `address`, `user` and `password` are there by themselves. What you answer to `create` as `login` is added, or replaces them, and an empty text removes one: `{"login": {"user": "", "password": "", "token": "…"}}`. Names are small letters, numbers and `_`, values are texts. The project's program finds them as `ACCESS_TOKEN` and so on.

## The description

```json
{
  "protocol": 1,
  "kind": "rabbitmq",
  "title": "RabbitMQ",
  "address": "https://mq1.example.com:15671",
  "connects": "Over HTTPS to the management plugin. The certificate is checked.",
  "login": [
    {"name": "user", "title": "Admin user", "required": true},
    {"name": "password", "title": "Password", "secret": true, "required": true}
  ],
  "rights": [
    {"name": "level", "title": "What it may do", "required": true,
     "choices": [{"value": "read", "title": "Read messages"}, {"value": "write", "title": "Read and send messages"}]},
    {"name": "names", "title": "Queues and exchanges", "required": true, "patterns": true}
  ],
  "renews": true
}
```

- `kind` is the name of this kind of service in the vault. Never change it later: the services that were added have it.
- `address` is an example, and says which form an address has: `https://…`, or a host with its usual port, such as `mq1.example.com:5671`. With `https://` in the example, `http://` is taken only for the vault's own machine.
- `connects` tells the human how the admin login gets there, and whether anybody could read it on the way.
- `login` has the fields of the admin login. `secret` ones are not shown while they are typed, `long` ones have several lines. `help` is a sentence below the field.
- `rights` is what a package can say. There are two kinds:
  - **A choice**, with `choices` **from the least to the most**. The ceiling is one of them, and everything up to it is allowed. Yes and no are a choice too: no comes first.
  - **A list of names**, without `choices`. It arrives as `["orders", "mail"]`. The ceiling names what may be in it, with a `*` at the end for everything that begins like this. With `patterns` a package may have such a `*` too, and your driver has to understand it. Names have letters, numbers and `_.:/@#=+-`, never begin with `-`, and never have `..` in them.
- A right that is not `required` can be missing. Then the account must not get anything of it.
- `gives` is a sentence for what every account gets. Without `rights` it has to be there.
- `renews` says that the driver can change the password of the admin account. Its login then needs a secret field `password`.

A word that is not in this list is refused, so that a slip does not go unnoticed.

## Its limits

A driver is stopped when its `seconds` are over, together with everything that it has started. What still runs when it ends is stopped too. On Linux it may use 2 GB of memory. A service may be a hostile one, so read no more of an answer than you expect.

## Trying it

`aipm vault driver try ./rabbitmq.py` shows what the vault understood. With an address it does everything once: it checks the login, makes an account, lists it, removes it, and removes it again.

```
aipm vault driver try ./rabbitmq.py https://localhost:15671 --login user=admin
```

It asks for the password, or reads the login as JSON from its input. `--right level=write` tries other rights. What the driver writes to its error output is shown here, and only here: a vault throws it away.

**Use a service that is there for trying**, never the real one, above all when an agent writes the driver: whoever tries it needs an admin login.

## Giving it to the vault

Put the file into a folder on the machine of the vault, and start the vault with that folder: `aipm vault serve --drivers /etc/aipm-vault/drivers`. The vault says at its start which drivers it found, and why it did not take one.

- **A driver gets the admin login of every service of its kind, and runs as the user of the vault. Trust it like the vault itself.** When an agent wrote it, read it before you put it there.
- The folder, the file and everything above them have to belong to root or to the vault's user, and nobody else may write to them.
- There is no way to add one through the page or the API, so nobody who takes over a co-admin can.
- The vault asks for the description only when it starts. Start it again after a change of the driver.
- What the driver needs has to be on that machine, such as Python for the example.
- When the vault runs without a driver, it cannot remove the accounts that this driver made. It keeps trying, and says so.
