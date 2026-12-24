#pragma once

namespace demo::shapes {

class Shape {
public:
    Shape();
    virtual ~Shape();
    virtual double area() const = 0;
    Shape &operator=(const Shape &other);
    template <typename T> void visit(T visitor);

private:
    int id;
};

class DEMO_API Square : public Shape {
public:
    double area() const;
};

struct Point {
    int x;
    int sum() { return x; }
};

enum class Kind { A, B };

using Id = int;

template <typename T>
T *first(T *items) {
    return items;
}

}  // namespace demo::shapes

extern "C" {
int c_entry(int argc);
}
