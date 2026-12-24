# flagd docs app

JavaScript for [flagd.dev](https://flagd.dev), built from one package so everything shares the same `@openfeature/flagd-core` version:

- **Playground** (`src/main.tsx`): an application for testing flagd's behavior.
  It allows users to define flags and experiment with various inputs to understand how flagd responds.
  Published to `docs/playground/playground.js`.
- **Homepage rollout demo** (`src/home.ts`): the "Roll out by editing a line" slider on the homepage.
  Published to `docs/assets/home.js`.

## Development

### Getting Started

You'll need to have Node.js installed on your machine.

1. Install [Node.js](https://nodejs.org/en/download/) version 18 or newer.
1. From the root of the project, run `make docs-app-dev`.
1. Open your browser and navigate to [http://localhost:5173/](http://localhost:5173/);

> [!NOTE]
> The dev server runs the playground only, and it's mostly unstyled because it inherits the styles from Mkdocs Material.
> To work on the homepage demo, publish it (see below) and run the docs site with `mkdocs serve`.

### Add a new scenario

A new scenario can be added to the playground by following these steps:

1. Add a new scenario file during the ``./src/scenarios`` directory.
1. Export a constant that conforms to the `Scenario` type.
1. Include the scenario in the scenarios objects at `./src/scenarios/index.ts`.

> [!NOTE]
> Make sure to update the docs once you're ready. This does not happen automatically! Please see below for more information.

### Publishing to the Docs

Build both outputs and copy them to the docs by running the following command from the root of the project:

```bash
make docs-app-publish
```

> [!NOTE]
> Bumping `@openfeature/flagd-core` (or any other dependency) only takes effect on the site after publishing.
