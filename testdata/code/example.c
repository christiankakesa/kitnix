#include <stdio.h>

#define LIMIT 10
#define MAX(a, b) ((a) > (b) ? (a) : (b))

struct later;

struct point {
    int x;
    int (*measure)(int);
};

typedef struct {
    int width;
} Size;

typedef struct node {
    struct node *next;
} Node;

typedef struct list {
    Node *head;
} list;

typedef int (*callback)(int);

enum color { RED, GREEN };

static int helper(int a);

char **names(void) {
    return NULL;
}

static int
helper(int a)
{
    struct point p = {a, NULL};
    return MAX(p.x, LIMIT);
}
