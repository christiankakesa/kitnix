#include "example.hpp"

using demo::shapes::Shape;

Shape::Shape() : id(0) {}

Shape::~Shape() {}

Shape &Shape::operator=(const Shape &other) {
    std::lock_guard<std::mutex> lock(mutex);
    Local copy(other);
    return *this;
}

template <typename T>
List<T>::List() {}

template <typename T>
void
List<T>::
append(T item)
{
    if CONSTEXPR (item) {
        grow();
    }
}

namespace {
void hidden() {}
}

int main() {
    return 0;
}
