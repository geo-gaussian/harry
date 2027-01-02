#include <sys/types.h>
#include <sys/ipc.h>
#include <sys/shm.h>
#include <sys/sem.h>
#include <sys/msg.h>
#include <errno.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#define SHM_BYTES 4096
#define MESSAGE_BYTES 128

struct probe_message {
    long type;
    char text[MESSAGE_BYTES];
};

static int fail(const char *operation) {
    fprintf(stderr, "%s: %s (%d)\n", operation, strerror(errno), errno);
    return 1;
}

static int parse_key(const char *text, key_t *out) {
    char *end = NULL;
    long value = strtol(text, &end, 10);
    if (text[0] == '\0' || end == NULL || *end != '\0' || value <= 0) {
        fprintf(stderr, "invalid key: %s\n", text);
        return 0;
    }
    *out = (key_t)value;
    return 1;
}

static int create_shm(key_t key, const char *marker) {
    int id = shmget(key, SHM_BYTES, IPC_CREAT | 0600);
    if (id < 0) {
        return -1;
    }
    void *address = shmat(id, NULL, 0);
    if (address == (void *)-1) {
        return -1;
    }
    memset(address, 0, SHM_BYTES);
    snprintf((char *)address, SHM_BYTES, "%s", marker);
    if (shmdt(address) != 0) {
        return -1;
    }
    return id;
}

static int create_msg(key_t key, const char *marker) {
    int id = msgget(key, IPC_CREAT | 0600);
    if (id < 0) {
        return -1;
    }
    struct probe_message message;
    memset(&message, 0, sizeof(message));
    message.type = 1;
    snprintf(message.text, sizeof(message.text), "%s", marker);
    if (msgsnd(id, &message, strlen(message.text), 0) != 0) {
        return -1;
    }
    return id;
}

static int create_objects(key_t key, const char *marker) {
    if (create_shm(key, marker) < 0) {
        return fail("shmget");
    }
    if (semget(key, 1, IPC_CREAT | 0600) < 0) {
        return fail("semget");
    }
    if (create_msg(key, marker) < 0) {
        return fail("msgget");
    }
    return 0;
}

static int read_objects(key_t key, const char *marker) {
    int shmid = shmget(key, 0, 0);
    if (shmid < 0) {
        return fail("shmget");
    }
    void *address = shmat(shmid, NULL, 0);
    if (address == (void *)-1) {
        return fail("shmat");
    }
    char actual[MESSAGE_BYTES];
    memset(actual, 0, sizeof(actual));
    snprintf(actual, sizeof(actual), "%s", (const char *)address);
    if (shmdt(address) != 0) {
        return fail("shmdt");
    }
    if (strcmp(actual, marker) != 0) {
        fprintf(stderr, "shm marker %s does not match %s\n", actual, marker);
        return 1;
    }
    if (semget(key, 0, 0) < 0) {
        return fail("semget");
    }
    int msgid = msgget(key, 0);
    if (msgid < 0) {
        return fail("msgget");
    }
    struct probe_message message;
    memset(&message, 0, sizeof(message));
    if (msgrcv(msgid, &message, sizeof(message.text), 0, 0) < 0) {
        return fail("msgrcv");
    }
    if (strcmp(message.text, marker) != 0) {
        fprintf(stderr, "msg marker %s does not match %s\n", message.text, marker);
        return 1;
    }
    printf("ok %s\n", marker);
    return 0;
}

static int exists_objects(key_t key) {
    if (shmget(key, 0, 0) < 0) {
        return fail("shmget");
    }
    if (semget(key, 0, 0) < 0) {
        return fail("semget");
    }
    if (msgget(key, 0) < 0) {
        return fail("msgget");
    }
    printf("exists\n");
    return 0;
}

static int absent_objects(key_t key) {
    if (shmget(key, 0, 0) >= 0) {
        fprintf(stderr, "shm unexpectedly visible\n");
        return 1;
    }
    if (errno != ENOENT) {
        return fail("shmget");
    }
    if (semget(key, 0, 0) >= 0) {
        fprintf(stderr, "sem unexpectedly visible\n");
        return 1;
    }
    if (errno != ENOENT) {
        return fail("semget");
    }
    if (msgget(key, 0) >= 0) {
        fprintf(stderr, "msg unexpectedly visible\n");
        return 1;
    }
    if (errno != ENOENT) {
        return fail("msgget");
    }
    printf("absent\n");
    return 0;
}

static int destroy_objects(key_t key) {
    int shmid = shmget(key, 0, 0);
    if (shmid < 0) {
        return fail("shmget");
    }
    if (shmctl(shmid, IPC_RMID, NULL) != 0) {
        return fail("shmctl");
    }
    int semid = semget(key, 0, 0);
    if (semid < 0) {
        return fail("semget");
    }
    if (semctl(semid, 0, IPC_RMID) != 0) {
        return fail("semctl");
    }
    int msgid = msgget(key, 0);
    if (msgid < 0) {
        return fail("msgget");
    }
    if (msgctl(msgid, IPC_RMID, NULL) != 0) {
        return fail("msgctl");
    }
    printf("destroyed\n");
    return 0;
}

static int release_objects(key_t key) {
    int shmid = shmget(key, 0, 0);
    if (shmid >= 0) {
        if (shmctl(shmid, IPC_RMID, NULL) != 0) {
            return fail("shmctl");
        }
    } else if (errno != ENOENT) {
        return fail("shmget");
    }
    int semid = semget(key, 0, 0);
    if (semid >= 0) {
        if (semctl(semid, 0, IPC_RMID) != 0) {
            return fail("semctl");
        }
    } else if (errno != ENOENT) {
        return fail("semget");
    }
    int msgid = msgget(key, 0);
    if (msgid >= 0) {
        if (msgctl(msgid, IPC_RMID, NULL) != 0) {
            return fail("msgctl");
        }
    } else if (errno != ENOENT) {
        return fail("msgget");
    }
    return 0;
}

static int roundtrip_shm(key_t key) {
    int shmid = create_shm(key, "probe");
    if (shmid < 0) {
        return fail("shmget");
    }
    void *address = shmat(shmid, NULL, 0);
    if (address == (void *)-1) {
        return fail("shmat");
    }
    int ok = strcmp((const char *)address, "probe") == 0;
    if (shmdt(address) != 0) {
        return fail("shmdt");
    }
    if (shmctl(shmid, IPC_RMID, NULL) != 0) {
        return fail("shmctl");
    }
    if (!ok) {
        fprintf(stderr, "shm roundtrip marker mismatch\n");
        return 1;
    }
    printf("ok shm\n");
    return 0;
}

static int roundtrip_sem(key_t key) {
    int id = semget(key, 1, IPC_CREAT | 0600);
    if (id < 0) {
        return fail("semget");
    }
    if (semctl(id, 0, IPC_RMID) != 0) {
        return fail("semctl");
    }
    printf("ok sem\n");
    return 0;
}

static int roundtrip_msg(key_t key) {
    int id = msgget(key, IPC_CREAT | 0600);
    if (id < 0) {
        return fail("msgget");
    }
    struct probe_message message;
    memset(&message, 0, sizeof(message));
    message.type = 1;
    snprintf(message.text, sizeof(message.text), "%s", "probe");
    if (msgsnd(id, &message, strlen(message.text), 0) != 0) {
        return fail("msgsnd");
    }
    memset(&message, 0, sizeof(message));
    if (msgrcv(id, &message, sizeof(message.text), 0, 0) < 0) {
        return fail("msgrcv");
    }
    int ok = strcmp(message.text, "probe") == 0;
    if (msgctl(id, IPC_RMID, NULL) != 0) {
        return fail("msgctl");
    }
    if (!ok) {
        fprintf(stderr, "msg roundtrip marker mismatch\n");
        return 1;
    }
    printf("ok msg\n");
    return 0;
}

static void usage(void) {
    fprintf(stderr, "usage: ipc-probe <mode> <key> [marker]\n");
}

int main(int argc, char **argv) {
    if (argc < 3) {
        usage();
        return 2;
    }
    key_t key;
    if (!parse_key(argv[2], &key)) {
        return 2;
    }
    const char *mode = argv[1];
    if (strcmp(mode, "hold") == 0 || strcmp(mode, "create") == 0) {
        if (argc < 4) {
            usage();
            return 2;
        }
        if (create_objects(key, argv[3]) != 0) {
            return 1;
        }
        printf("%s %s\n", mode, argv[3]);
        return 0;
    }
    if (strcmp(mode, "read") == 0) {
        if (argc < 4) {
            usage();
            return 2;
        }
        return read_objects(key, argv[3]);
    }
    if (strcmp(mode, "exists") == 0) {
        return exists_objects(key);
    }
    if (strcmp(mode, "absent") == 0) {
        return absent_objects(key);
    }
    if (strcmp(mode, "destroy") == 0) {
        return destroy_objects(key);
    }
    if (strcmp(mode, "release") == 0) {
        return release_objects(key);
    }
    if (strcmp(mode, "shm") == 0) {
        return roundtrip_shm(key);
    }
    if (strcmp(mode, "sem") == 0) {
        return roundtrip_sem(key);
    }
    if (strcmp(mode, "msg") == 0) {
        return roundtrip_msg(key);
    }
    usage();
    return 2;
}
