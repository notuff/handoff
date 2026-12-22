# Security policy

## Reporting a vulnerability

Please do not open a public issue for a security problem.

Report it privately through GitHub: open the **Security** tab of this repository and choose **Report a vulnerability**. The maintainer aims to reply within a week.

## What counts

- The checker or a hook prints, logs or caches a secret instead of masking it.
- The secret scan (rule S001) misses a common token or key format.
- A hook runs commands or reads files outside the project it was started in.
- Anything else that could expose data from a user's machine or repository.

A secret scan miss is worth reporting even if it seems small: this plugin exists to keep secrets out of files that agents read.

## Supported versions

Only the latest release gets security fixes while the project is below 1.0.
