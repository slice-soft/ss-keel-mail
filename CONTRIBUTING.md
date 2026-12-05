
# Contributing to ss-keel-mail

The base contributing guide — workflow, commit conventions, PR guidelines, and community standards — lives in the [ss-community](https://github.com/slice-soft/ss-community/blob/main/CONTRIBUTING.md) repository. Read it first.

This document covers only what is specific to this repository.

---

## Getting Started

> Requirements
>- Go 1.26+
>- Git
>- Docker (optional): [Mailpit](https://mailpit.axllent.org) to see real messages while you develop


1. **Fork the repository**
2. **Clone your fork**
   ```bash
   git clone https://github.com/YOUR_USERNAME/ss-keel-mail.git
   cd ss-keel-mail
   ```

3. **Install dependencies**
   ```bash
   go mod download
   ```

4. **Create a branch**
   ```bash
   git checkout -b feat/your-feature-name
   ```

### Testing

```bash
# Run all tests
go test ./...

# Run tests with coverage
go test -cover ./...

```

Tests need no external service: SendGrid runs against `httptest` and SMTP against an in-process fake server.
