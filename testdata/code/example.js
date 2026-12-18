class Counter {
  constructor() {
    this.n = 0;
  }

  increment() {
    this.n += 1;
  }
}

function makeCounter() {
  return new Counter();
}

const add = (a, b) => a + b;

function* ids() {
  yield 1;
}

module.exports = { Counter, makeCounter, add };

const inc = (n) => n + 1, dec = (n) => n - 1;

class Store {
  onChange = () => {
    this.dirty = true;
  };
}
